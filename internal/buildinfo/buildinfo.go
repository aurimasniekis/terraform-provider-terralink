// Package buildinfo works out the version a TerraLink binary reports.
package buildinfo

import "runtime/debug"

// Version returns linked, the value set at build time with
// -ldflags "-X main.version=...", unless it is still the "dev" placeholder.
// Then it returns the module version the Go toolchain recorded in info, which
// is how a binary built by "go install module@vX.Y.Z" reports its version.
// "(devel)" and an empty version are not versions, so "dev" is kept for them.
func Version(linked string, info *debug.BuildInfo) string {
	if linked != "dev" || info == nil {
		return linked
	}
	if v := info.Main.Version; v != "" && v != "(devel)" {
		return v
	}
	return linked
}

// Current resolves the version of the running binary; see Version.
func Current(linked string) string {
	info, _ := debug.ReadBuildInfo()
	return Version(linked, info)
}
