// Raises the ranges package.json declares with Yarn Berry ("berry"), Yarn Classic ("classic") or
// pnpm ("pnpm"), and names what it left out as JS_DEPENDENCY_LEFT_OUT markers. One package none of
// them can resolve ends the whole command, so the command runs again without it.
const { spawnSync } = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");

const manager = process.argv[2];
const PLAIN_RANGE = /^(?:[\^~<>=]{0,2} ?v?\d|[xX*]|$)/;
const PACKAGE_NAME = /^(@[\w.~-]+\/)?[\w.~][\w.~-]*$/;
const UNRESOLVED = [
  // Yarn Berry: "@scope/name@^1.0.0 can't be resolved to a satisfying range"
  /(@?[^@\s]+)@[^@\n]* (?:can't be resolved to a satisfying range|has multiple possible upgrade strategies)/g,
  // pnpm and Yarn Classic: "https://registry/@scope%2fname: Not Found"
  /\/(@[^/\s:]+%2f[^/\s:]+|[^/\s:]+): (?:not found|forbidden|unauthorized)/gi,
];

function run(command, args) {
  const result = spawnSync(command, args, { encoding: "utf8", maxBuffer: Infinity, stdio: ["ignore", "pipe", "pipe"] });
  return { ok: result.status === 0, stdout: result.stdout || "", stderr: result.stderr || String(result.error || "") };
}

// Every package.json the command upgrades: Yarn Berry's `up` covers the whole project, the other
// two only the folder they run in.
function manifests() {
  const listed = manager === "berry" ? run("yarn", ["workspaces", "list", "--json"]) : { ok: false };
  const folders = listed.ok ? listed.stdout.trim().split("\n").map((line) => JSON.parse(line).location) : ["."];
  return folders.map((folder) => JSON.parse(fs.readFileSync(path.join(folder, "package.json"), "utf8")));
}

const projects = manifests();
const names = new Set();
const leftOut = new Map();
const flags = new Map();
for (const project of projects) {
  for (const section of ["dependencies", "devDependencies", "optionalDependencies"]) {
    for (const [name, range] of Object.entries(project[section] || {})) {
      const version = range.replace(/^npm:/, "").trim();
      names.add(name);
      // `yarn up` writes every range with the project's default prefix unless a flag says otherwise,
      // and a flag counts for the whole command. A name takes the strictest range it has anywhere.
      if (/^=?v?\d+\.\d+\.\d+/.test(version) && !/[\s|]/.test(version)) flags.set(name, "--exact");
      else if (version.startsWith("~") && !flags.has(name)) flags.set(name, "--tilde");
      // `yarn up` looks the local name up in the registry whatever the range says, so an alias, a
      // path, a patch or a repository would end the command or be replaced by the package that
      // happens to have that name. The other two managers keep those forms by themselves.
      const isVersion = PLAIN_RANGE.test(version) && !/[:/]/.test(version);
      if (manager === "berry" && !isVersion) {
        leftOut.set(name, "not declared as a plain version");
      } else if (manager === "berry" && projects.some((other) => other.name === name)) {
        leftOut.set(name, "a workspace of this project");
      }
    }
  }
}

function upgrade() {
  const wanted = [...names].filter((name) => !leftOut.has(name) && PACKAGE_NAME.test(name));
  if (manager === "pnpm") {
    return run("pnpm", ["update", "--latest", ...[...leftOut.keys()].map((name) => `!${name}`)]);
  }
  if (wanted.length === 0) {
    return { ok: true, stdout: "Nothing is declared as a plain version\n", stderr: "" };
  }
  if (manager === "berry") {
    const raised = { ok: true, stdout: "", stderr: "" };
    for (const flag of ["--exact", "--tilde", undefined]) {
      const group = wanted.filter((name) => flags.get(name) === flag);
      if (!raised.ok || group.length === 0) continue;
      const { ok, stdout, stderr } = run("yarn", ["up", ...(flag ? [flag] : []), ...group]);
      Object.assign(raised, { ok, stdout: raised.stdout + stdout, stderr: raised.stderr + stderr });
    }
    return raised;
  }
  return run("yarn", ["upgrade", "--latest", ...(leftOut.size > 0 ? wanted : [])]);
}

let result;
for (;;) {
  result = upgrade();
  process.stdout.write(result.stdout + result.stderr);
  if (result.ok) break;

  const output = (result.stdout + result.stderr).replace(/\x1b\[[0-9;]*m/g, "");
  const unresolved = UNRESOLVED.flatMap((pattern) => [...output.matchAll(pattern)])
    .map((match) => match[1].replace(/%2f/i, "/"))
    .filter((name) => names.has(name) && !leftOut.has(name));
  if (unresolved.length === 0) break;

  unresolved.forEach((name) => leftOut.set(name, `${manager === "pnpm" ? "pnpm" : "yarn"} could not resolve it`));
  console.log(`Trying again without ${unresolved.join(", ")}...`);
}

for (const [name, reason] of leftOut) {
  console.log(`JS_DEPENDENCY_LEFT_OUT=\`${name}\` (${reason})`);
}
process.exitCode = result.ok ? 0 : 1;
