package selfupdate

import cliforgeSelfupdate "github.com/rios0rios0/cliforge/pkg/selfupdate"

const (
	// releaseSignerWorkflow is the workflow that builds, attests and publishes every release of
	// autoupdate, which install.sh names SIGNER_WORKFLOW.
	releaseSignerWorkflow = "rios0rios0/pipelines/.github/workflows/go-binary.yaml"
	// attestationBundledSince is the first release that publishes its attestation as
	// attestation.jsonl, which install.sh names BUNDLED_SINCE.
	attestationBundledSince = "1.10.0"
)

type Repository struct{}

func NewRepository() *Repository {
	return &Repository{}
}

func (r *Repository) Execute(version string, dryRun, force bool) error {
	cmd := cliforgeSelfupdate.NewCommand("rios0rios0", "autoupdate", "autoupdate", version).
		WithAttestation(attestation())
	return cmd.Execute(dryRun, force)
}

// attestation is how self-update verifies the build provenance of the release it installs: with
// the signer workflow install.sh trusts, and expecting attestation.jsonl from the release
// install.sh expects it from.
func attestation() cliforgeSelfupdate.AttestationPolicy {
	return cliforgeSelfupdate.AttestationPolicy{
		SignerWorkflow: releaseSignerWorkflow,
		BundledSince:   attestationBundledSince,
	}
}
