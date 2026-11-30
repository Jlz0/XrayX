package version

import (
	"strings"
	"testing"
)

func TestShort(t *testing.T) {
	got := Short()
	if !strings.HasPrefix(got, Codename) || !strings.Contains(got, Version) {
		t.Fatalf("Short() = %q, want it to contain %q and %q", got, Codename, Version)
	}
}

func TestFullContainsCoreVersion(t *testing.T) {
	out := Full()
	for _, want := range []string{Codename, Version, "Xray-core:", "Commit:", "BuildDate:", "Go:", "Platform:"} {
		if !strings.Contains(out, want) {
			t.Errorf("Full() is missing %q:\n%s", want, out)
		}
	}
}

func TestXrayCoreVersion(t *testing.T) {
	// Under `go test` the module build info is present for package dependencies,
	// so the linked Xray-core version is expected to be readable. "unknown" is
	// still accepted for toolchains that strip build info.
	got := XrayCoreVersion()
	if got == "" {
		t.Fatal("XrayCoreVersion() must never return an empty string")
	}
	if got != "unknown" && !strings.HasPrefix(got, "v") {
		t.Fatalf("XrayCoreVersion() = %q, want a module version or \"unknown\"", got)
	}
}
