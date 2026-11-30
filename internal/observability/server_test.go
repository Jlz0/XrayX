package observability

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func newTestServer(t *testing.T, snap Snapshot) *Server {
	t.Helper()
	server := New(func() Snapshot { return snap })
	if err := server.Start("127.0.0.1:0", "/status"); err != nil {
		t.Fatalf("Start() = %v", err)
	}
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Logf("Close() = %v", err)
		}
	})
	return server
}

func get(t *testing.T, server *Server, path string) (int, string) {
	t.Helper()
	response, err := http.Get("http://" + server.Addr() + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return response.StatusCode, string(body)
}

func TestHealthAndStatus(t *testing.T) {
	server := newTestServer(t, Snapshot{
		Version:       "v1.0.0",
		XrayCore:      "v1.260327.1-0.20261109052709-676eaf66f8f0",
		StartedAt:     time.Now().Add(-90 * time.Second),
		UptimeSeconds: 90,
		Running:       true,
		Nodes: []Node{
			{PanelType: "SSpanel", PanelHost: "http://127.0.0.1:667", NodeID: 41, Tag: "V2ray_0.0.0.0_443", State: "running"},
		},
	})

	if code, body := get(t, server, "/healthz"); code != http.StatusOK || !strings.Contains(body, `"ok"`) {
		t.Fatalf("/healthz = %d %s", code, body)
	}

	code, body := get(t, server, "/status")
	if code != http.StatusOK {
		t.Fatalf("/status = %d %s", code, body)
	}
	var snap Snapshot
	if err := json.Unmarshal([]byte(body), &snap); err != nil {
		t.Fatalf("decode status: %v (%s)", err, body)
	}
	if snap.XrayCore == "" || len(snap.Nodes) != 1 || snap.Nodes[0].State != "running" {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	if code, _ := get(t, server, "/readyz"); code != http.StatusOK {
		t.Fatalf("/readyz = %d, want 200 when a node is running", code)
	}

	code, metrics := get(t, server, "/metrics")
	if code != http.StatusOK {
		t.Fatalf("/metrics = %d", code)
	}
	for _, want := range []string{"xrayx_build_info", "xrayx_uptime_seconds", `xrayx_nodes{state="running"} 1`} {
		if !strings.Contains(metrics, want) {
			t.Errorf("/metrics is missing %q:\n%s", want, metrics)
		}
	}
}

func TestReadyIs503WithoutRunningNode(t *testing.T) {
	server := newTestServer(t, Snapshot{
		Running: true,
		Nodes:   []Node{{PanelType: "SSpanel", NodeID: 1, State: "pending"}},
	})
	if code, body := get(t, server, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("/readyz = %d %s, want 503", code, body)
	}
}

func TestStartWithEmptyAddrIsNoop(t *testing.T) {
	server := New(func() Snapshot { return Snapshot{} })
	if err := server.Start("", "/status"); err != nil {
		t.Fatalf("Start(\"\") = %v, want nil", err)
	}
	if server.Addr() != "" {
		t.Fatalf("Addr() = %q, want empty", server.Addr())
	}
	if err := server.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	if err := server.Close(); err != nil {
		t.Fatalf("second Close() = %v, want nil", err)
	}
}

func TestStatusWithoutSnapshotProvider(t *testing.T) {
	server := New(nil)
	if err := server.Start("127.0.0.1:0", ""); err != nil {
		t.Fatalf("Start() = %v", err)
	}
	defer func() { _ = server.Close() }()

	// The default path is /status when none is configured.
	code, body := get(t, server, "/status")
	if code != http.StatusOK {
		t.Fatalf("/status = %d %s", code, body)
	}
	if !strings.Contains(body, `"nodes": []`) {
		t.Fatalf("empty node list expected, got %s", body)
	}
}

func TestBindFailureIsReported(t *testing.T) {
	first := newTestServer(t, Snapshot{})
	second := New(func() Snapshot { return Snapshot{} })
	if err := second.Start(first.Addr(), "/status"); err == nil {
		_ = second.Close()
		t.Fatal("Start() on an occupied address = nil error, want a bind error")
	}
}
