package selfupdate

import cliforgeSelfupdate "github.com/rios0rios0/cliforge/pkg/selfupdate"

// Attestation exposes attestation to the external test package.
func Attestation() cliforgeSelfupdate.AttestationPolicy { return attestation() }
