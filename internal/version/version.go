// Package version exposes build-time version information for XrayX together
// with the exact Xray-core release that was linked into this binary.
//
// The Xray-core version is the single most important fact for operators: the
// panel backend itself does not carry proxy protocol code, but every upstream
// security fix in Xray-core lands in this binary through the module version.
// Keeping it readable at runtime (and printing it at startup) makes
// "which core am I actually running" answerable without guessing.
package version

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// Values overridden at build time:
//
//	go build -ldflags "\
//	  -X github.com/Jlz0/XrayX/internal/version.Version=v1.0.0 \
//	  -X github.com/Jlz0/XrayX/internal/version.Commit=$(git rev-parse --short HEAD) \
//	  -X github.com/Jlz0/XrayX/internal/version.BuildDate=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
var (
	// Version is the XrayX semantic version.
	Version = "v1.0.0"
	// Commit is the source revision this binary was built from.
	Commit = "unknown"
	// BuildDate is the UTC build timestamp.
	BuildDate = "unknown"
	// Codename is the product name used in logs and CLI output.
	Codename = "XrayX"
	// Intro is a one-line product description.
	Intro = "An independent panel backend framework driving Xray-core"
)

// XrayCoreModule is the module path of the proxy core XrayX drives.
const XrayCoreModule = "github.com/xtls/xray-core"

// XrayCoreVersion reports the Xray-core module version linked into this
// binary, as recorded by the Go toolchain in the module build info.
//
// It returns "unknown" when build information is unavailable (for example in
// `go test` binaries built without module info).
func XrayCoreVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info == nil {
		return "unknown"
	}
	for _, dep := range info.Deps {
		if dep.Path == XrayCoreModule {
			if dep.Replace != nil && dep.Replace.Version != "" {
				return dep.Replace.Version
			}
			if dep.Version != "" {
				return dep.Version
			}
			return "unknown"
		}
	}
	return "unknown"
}

// Short returns "XrayX v1.0.0" style identifier.
func Short() string {
	return fmt.Sprintf("%s %s", Codename, Version)
}

// Full returns the multi-line version block printed by `XrayX version` and at
// startup. Every line is stable and machine-greppable on purpose: operators and
// release tooling both parse it.
func Full() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s)\n", Short(), Intro)
	fmt.Fprintf(&b, "  Xray-core: %s\n", XrayCoreVersion())
	fmt.Fprintf(&b, "  Commit:    %s\n", Commit)
	fmt.Fprintf(&b, "  BuildDate: %s\n", BuildDate)
	fmt.Fprintf(&b, "  Go:        %s\n", runtime.Version())
	fmt.Fprintf(&b, "  Platform:  %s/%s\n", runtime.GOOS, runtime.GOARCH)
	return b.String()
}
