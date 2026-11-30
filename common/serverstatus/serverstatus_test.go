package serverstatus

import "testing"

func TestGetSystemInfoDoesNotPanic(t *testing.T) {
	cpu, mem, disk, _, err := GetSystemInfo()
	if err != nil {
		// A sandboxed/container environment may lack /proc; the call must still
		// return usable values instead of panicking.
		t.Logf("GetSystemInfo reported problems: %v", err)
	}
	for name, value := range map[string]float64{"cpu": cpu, "mem": mem, "disk": disk} {
		if value < 0 || value > 100 {
			t.Fatalf("%s usage out of range: %v", name, value)
		}
	}
}

func TestDiskRoot(t *testing.T) {
	if root := diskRoot(); root == "" {
		t.Fatal("empty disk root")
	}
}

func TestClampPercent(t *testing.T) {
	nan := clampPercent(clampPercent(0) / 0)
	if nan != 0 {
		t.Fatalf("NaN should map to 0, got %v", nan)
	}
	if got := clampPercent(-1); got != 0 {
		t.Fatalf("got %v, want 0", got)
	}
	if got := clampPercent(101); got != 100 {
		t.Fatalf("got %v, want 100", got)
	}
}
