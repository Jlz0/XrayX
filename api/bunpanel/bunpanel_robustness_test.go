package bunpanel

import (
	"encoding/json"
	"testing"

	"github.com/Jlz0/XrayX/api"
)

func newTestClient() *APIClient {
	return New(&api.Config{
		APIHost:    "http://127.0.0.1:1",
		Key:        "test-key",
		NodeID:     1,
		NodeType:   "V2ray",
		SpeedLimit: 100,
	})
}

// TestParseNodeInfoBrokenSettings pins the "half initialised struct" fix: the
// unmarshal errors of the ws/grpc/tcp/reality settings were all discarded.
func TestParseNodeInfoBrokenSettings(t *testing.T) {
	client := newTestClient()
	for _, server := range []*Server{
		{Port: 443, WsSettings: json.RawMessage(`"not-an-object"`)},
		{Port: 443, GrpcSettings: json.RawMessage(`[1,2,3]`)},
		{Port: 443, TcpSettings: json.RawMessage(`"not-an-object"`)},
		{Port: 443, RealitySettings: json.RawMessage(`"not-an-object"`)},
	} {
		if _, err := client.ParseNodeInfo(server); err == nil {
			t.Fatalf("broken settings %s were accepted", server.WsSettings)
		}
	}
	if _, err := client.ParseNodeInfo(nil); err == nil {
		t.Fatal("nil node config was accepted")
	}
}

// TestParseNodeInfoAppliesSpeedLimit pins the missing assignment: the node speed
// limit was declared but never filled, so the configured SpeedLimit was ignored.
func TestParseNodeInfoAppliesSpeedLimit(t *testing.T) {
	client := newTestClient()
	nodeInfo, err := client.ParseNodeInfo(&Server{Port: 443, Network: "ws", WsSettings: json.RawMessage(`{"path":"/ray","headers":{"Host":"h.example.com"}}`)})
	if err != nil {
		t.Fatalf("parse node info: %v", err)
	}
	if want := uint64((100 * 1000000) / 8); nodeInfo.SpeedLimit != want {
		t.Fatalf("SpeedLimit = %d, want %d", nodeInfo.SpeedLimit, want)
	}
	if nodeInfo.Path != "/ray" || nodeInfo.Host != "h.example.com" {
		t.Fatalf("path/host = %q/%q", nodeInfo.Path, nodeInfo.Host)
	}
}

// TestParseUserListResponseNil guards the exported helper.
func TestParseUserListResponseNil(t *testing.T) {
	client := newTestClient()
	if _, err := client.ParseUserListResponse(nil); err == nil {
		t.Fatal("nil user list response was accepted")
	}
}
