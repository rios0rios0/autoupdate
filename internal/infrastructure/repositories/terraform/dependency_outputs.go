package terraform

import (
	"fmt"
	"path"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	logger "github.com/sirupsen/logrus"
	"github.com/zclconf/go-cty/cty"
)

// dependencyOutputLength is how many steps `dependency.<name>.outputs.<output>` takes.
const dependencyOutputLength = 4

// outputHop follows an input value the configuration config of unit sets from another
// configuration's outputs. It reports false when the value is not such a reference, and
// otherwise returns the chain it reaches, with the branches it cannot follow.
type outputHop func(unit terragruntUnit, config *terragruntConfig, value hclsyntax.Expression) (chartChain, bool)

// inputFollower is an outputHop bound to the unit and configuration an input is read in.
type inputFollower func(value hclsyntax.Expression) (chartChain, bool)

// dependencyOutputHop follows `dependency.<name>.outputs.<output>[.<key>...]`: through the
// dependency's config_path to that configuration's root module, to the output's value and
// the keys of the objects it gives, and on to the chain of the variable it ends at -- the
// variable's default, its callers and its own Terragrunt inputs. A local of the module that
// holds the variable is read through. Anything else ends that branch.
func (s *chartScan) dependencyOutputHop(walk *chainWalk) outputHop {
	return func(unit terragruntUnit, config *terragruntConfig, value hclsyntax.Expression) (chartChain, bool) {
		reference, ok := dependencyOutput(value)
		if !ok {
			return chartChain{sites: nil, hold: holdNone, blocked: nil}, false
		}

		at := fmt.Sprintf("`%s:%d`", config.file.path, value.Range().Start.Line)
		target, reason := s.terragrunt.dependencyUnit(unit, reference.dependency)
		if reason != "" {
			return blockedOutput(at, reason), true
		}

		chain := chartChain{sites: nil, hold: holdNone, blocked: nil}
		declared := false
		for _, dir := range s.allDirs {
			if !target.names(dir) || len(s.modules[dir].outputs[reference.output]) == 0 {
				continue
			}
			declared = true
			chain.join(s.outputChain(dir, reference, at, walk))
		}
		if !declared {
			return blockedOutput(at, fmt.Sprintf("no root module of `%s` declares the output `%s`",
				target.dir, reference.output)), true
		}
		return chain, true
	}
}

// outputChain follows the output a reference reads in the module in dir to the chain of the
// variable it gives.
func (s *chartScan) outputChain(dir string, reference outputReference, at string, walk *chainWalk) chartChain {
	declarations := s.modules[dir].outputs[reference.output]
	if len(declarations) != 1 {
		return blockedOutput(at, fmt.Sprintf("`%s` declares the output `%s` more than once", dir, reference.output))
	}

	expr := declarations[0].value
	for _, key := range reference.keys {
		object, isObject := unwrap(expr).(*hclsyntax.ObjectConsExpr)
		if !isObject {
			return blockedOutput(at, fmt.Sprintf("the output `%s` of `%s` is not an object holding `%s`",
				reference.output, dir, key))
		}
		values, found := objectValue(object, key)
		if !found {
			return blockedOutput(at, fmt.Sprintf("the output `%s` of `%s` holds no `%s`", reference.output, dir, key))
		}
		expr = values[0]
	}

	variable, reason := s.modules[dir].variableBehind(expr)
	if reason != "" {
		return blockedOutput(at, fmt.Sprintf("the output `%s` of `%s` gives %s", reference.output, dir, reason))
	}
	chain, reason := s.variableChain(dir, variable, walk)
	if reason != "" {
		return blockedOutput(at, fmt.Sprintf("`var.%s` of `%s` %s", variable, dir, reason))
	}
	return chain
}

// variableBehind returns the variable expr reads, directly or through locals of the module
// set exactly once, or why it cannot tell.
func (m *moduleDir) variableBehind(expr hclsyntax.Expression) (string, string) {
	seen := make(map[string]bool)
	for {
		if variable := referenceTo(expr, "var"); variable != "" {
			return variable, ""
		}
		local := referenceTo(expr, "local")
		if local == "" {
			return "", "an expression rather than a variable"
		}
		if seen[local] || len(m.locals[local]) != 1 {
			return "", fmt.Sprintf("`local.%s`, which the module does not set once to a variable", local)
		}
		seen[local] = true
		expr = m.locals[local][0]
	}
}

// outputReference is a `dependency.<name>.outputs.<output>.<key>...` reference.
type outputReference struct {
	dependency string
	output     string
	keys       []string
}

// dependencyOutput reads value as a reference to a dependency's output, then attributes or
// literal keys of the objects it gives.
func dependencyOutput(value hclsyntax.Expression) (outputReference, bool) {
	traversal, ok := unwrap(value).(*hclsyntax.ScopeTraversalExpr)
	if !ok || len(traversal.Traversal) < dependencyOutputLength ||
		traversal.Traversal.RootName() != terragruntBlockDep {
		return outputReference{}, false
	}

	steps := make([]string, 0, len(traversal.Traversal)-1)
	for _, step := range traversal.Traversal[1:] {
		switch typed := step.(type) {
		case hcl.TraverseAttr:
			steps = append(steps, typed.Name)
		case hcl.TraverseIndex:
			key, isString := indexKey(typed)
			if !isString {
				return outputReference{}, false
			}
			steps = append(steps, key)
		default:
			return outputReference{}, false
		}
	}
	if steps[1] != "outputs" {
		return outputReference{}, false
	}
	return outputReference{dependency: steps[0], output: steps[2], keys: steps[3:]}, true
}

// dependencyUnit returns the unit a dependency of unit names through its config_path, or why
// it cannot tell. The dependency block is the first of that name among the unit's
// configurations, its own first.
func (t *terragruntScan) dependencyUnit(unit terragruntUnit, name string) (terragruntUnit, string) {
	for _, config := range unit.configs {
		expr, found := config.dependencies[name]
		if !found {
			continue
		}
		context := pathContext{dir: unit.dir, configDir: path.Dir(config.file.path)}
		resolved, ok := localPathIn(context, expr)
		if !ok || strings.Contains(resolved, sourceSegmentPlaceholder) {
			return terragruntUnit{}, fmt.Sprintf("the `config_path` of the dependency `%s` is computed", name)
		}
		configPath := path.Join(resolved, terragruntDefaultParent)
		if _, exists := t.configs[configPath]; !exists {
			return terragruntUnit{}, fmt.Sprintf("the dependency `%s` names `%s`, which holds no configuration",
				name, resolved)
		}
		return t.unit(configPath), ""
	}
	return terragruntUnit{}, fmt.Sprintf("no dependency `%s` is declared", name)
}

// blockedOutput is a branch the hop cannot follow, logged and reported.
func blockedOutput(at, reason string) chartChain {
	logger.Debugf("[terraform] %s: leaving a dependency output alone: %s", at, reason)
	return chartChain{
		sites:   nil,
		hold:    holdNone,
		blocked: []string{"the Terragrunt input at " + at + " reads a dependency output: " + reason},
	}
}

// unwrap returns the expression a template made of one interpolation wraps.
func unwrap(expr hclsyntax.Expression) hclsyntax.Expression {
	if wrapped, ok := expr.(*hclsyntax.TemplateWrapExpr); ok {
		return wrapped.Wrapped
	}
	return expr
}

// indexKey returns the key of an index step written as a literal string.
func indexKey(step hcl.TraverseIndex) (string, bool) {
	if !step.Key.IsKnown() || step.Key.IsNull() || !step.Key.Type().Equals(cty.String) {
		return "", false
	}
	return step.Key.AsString(), true
}
