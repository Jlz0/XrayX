package panel

import (
	"errors"
	"strings"
	"testing"

	"github.com/Jlz0/XrayX/api"
)

func TestStatusReportsNodeStates(t *testing.T) {
	p := New(&Config{NodesConfig: []*NodesConfig{
		{PanelType: "SSpanel", ApiConfig: &api.Config{APIHost: "http://panel-a", NodeID: 41, NodeType: "V2ray"}},
		{PanelType: "NewV2board", ApiConfig: &api.Config{APIHost: "http://panel-b", NodeID: 42, NodeType: "V2ray"}},
	}})
	p.resetStatus(2)

	p.setNodeIdentity(0, "SSpanel", "http://panel-a", 41, "")
	p.setNodeRunning(0, "V2ray_0.0.0.0_443")
	p.setNodeIdentity(1, "NewV2board", "http://panel-b", 42, "")
	p.setNodePending(1, errors.New("connection refused"))
	p.setRuntimeRunning(true)

	snapshot := p.Status()
	if !snapshot.Running {
		t.Fatal("snapshot.Running = false, want true")
	}
	if snapshot.XrayCore == "" {
		t.Fatal("snapshot.XrayCore is empty")
	}
	if len(snapshot.Nodes) != 2 {
		t.Fatalf("len(snapshot.Nodes) = %d, want 2", len(snapshot.Nodes))
	}
	if snapshot.Nodes[0].State != nodeStateRunning || snapshot.Nodes[0].Tag != "V2ray_0.0.0.0_443" {
		t.Fatalf("unexpected node 0: %+v", snapshot.Nodes[0])
	}
	if snapshot.Nodes[1].State != nodeStatePending || snapshot.Nodes[1].Attempts != 1 ||
		snapshot.Nodes[1].LastError == "" {
		t.Fatalf("unexpected node 1: %+v", snapshot.Nodes[1])
	}

	p.setNodeFailed(1, errors.New("unsupported node type"))
	p.setRuntimeRunning(false)
	snapshot = p.Status()
	if snapshot.Running {
		t.Fatal("snapshot.Running = true after shutdown")
	}
	if snapshot.Nodes[1].State != nodeStateFailed {
		t.Fatalf("node 1 state = %q, want failed", snapshot.Nodes[1].State)
	}
	if snapshot.UptimeSeconds != 0 {
		t.Fatalf("UptimeSeconds = %d after shutdown, want 0", snapshot.UptimeSeconds)
	}
}

func TestStatusErrorIsScrubbedAndTruncated(t *testing.T) {
	err := errors.New(`Get "http://127.0.0.1:667/mod_mu/nodes/41/info?key=supersecret&muKey=another": connection refused`)
	got := sanitizeStatusError(err)
	if strings.Contains(got, "supersecret") || strings.Contains(got, "another") {
		t.Fatalf("credentials leaked into the status document: %q", got)
	}
	if !strings.Contains(got, "key=***") || !strings.Contains(got, "muKey=***") {
		t.Fatalf("credentials were not masked: %q", got)
	}

	long := errors.New(strings.Repeat("x", maxStatusErrorLen+50))
	if len(sanitizeStatusError(long)) > maxStatusErrorLen+3 {
		t.Fatalf("long error was not truncated: %d chars", len(sanitizeStatusError(long)))
	}
	if sanitizeStatusError(nil) != "" {
		t.Fatal("nil error must render as an empty string")
	}
}

func TestStatusIsEmptyBeforeStart(t *testing.T) {
	p := New(&Config{})
	snapshot := p.Status()
	if snapshot.Running || len(snapshot.Nodes) != 0 {
		t.Fatalf("unexpected pre-start snapshot: %+v", snapshot)
	}
}

func TestObservabilityConfigDefaultsAndValidation(t *testing.T) {
	cfg := &Config{NodesConfig: []*NodesConfig{validNode()}, Observability: &ObservabilityConfig{Listen: "127.0.0.1:8081"}}
	cfg.ApplyDefaults()
	if cfg.Observability.Path != "/status" {
		t.Fatalf("Path default = %q, want /status", cfg.Observability.Path)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}

	bad := &Config{NodesConfig: []*NodesConfig{validNode()}, Observability: &ObservabilityConfig{Listen: "8081"}}
	bad.ApplyDefaults()
	if err := bad.Validate(); err == nil {
		t.Fatal("Validate() = nil for a Listen without a host, want an error")
	}

	badPath := &Config{NodesConfig: []*NodesConfig{validNode()}, Observability: &ObservabilityConfig{Listen: "127.0.0.1:8081", Path: "status"}}
	badPath.ApplyDefaults()
	if err := badPath.Validate(); err == nil {
		t.Fatal("Validate() = nil for a Path without a leading slash, want an error")
	}
}
