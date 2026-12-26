package engine

import "runtime/debug"

// Version is set at build time with -ldflags "-X ...engine.Version=v1.2.3".
// Programs installed with go install report their module version instead.
var Version = "dev"

func init() {
	if b, ok := debug.ReadBuildInfo(); ok && Version == "dev" && b.Main.Version != "" && b.Main.Version != "(devel)" {
		Version = b.Main.Version
	}
}
