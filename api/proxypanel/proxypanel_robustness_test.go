package proxypanel

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Jlz0/XrayX/api"
)

// TestAPIPathMatchesLegacyPaths guards the extracted apiPath helper: the request
// paths of the panel must stay byte identical to the pre-refactor literals.
func TestAPIPathMatchesLegacyPaths(t *testing.T) {
	cases := []struct {
		nodeType string
		want     string
	}{
		{"V2ray", "/api/v2ray/v1/node/7"},
		{"Vmess", "/api/v2ray/v1/node/7"},
		{"Vless", "/api/v2ray/v1/node/7"},
		{"Trojan", "/api/trojan/v1/node/7"},
		{"Shadowsocks", "/api/ss/v1/node/7"},
	}
	for _, tc := range cases {
		client := New(&api.Config{APIHost: "http://127.0.0.1:1", Key: "k", NodeID: 7, NodeType: tc.nodeType})
		got, err := client.apiPath("node")
		if err != nil {
			t.Fatalf("%s: apiPath failed: %v", tc.nodeType, err)
		}
		if got != tc.want {
			t.Fatalf("%s: apiPath = %q, want %q", tc.nodeType, got, tc.want)
		}
	}

	client := New(&api.Config{APIHost: "http://127.0.0.1:1", Key: "k", NodeID: 7, NodeType: "Wireguard"})
	if _, err := client.apiPath("node"); err == nil {
		t.Fatal("unsupported node type was accepted")
	}
}

// TestGetNodeRuleSkipsInvalidPattern replaces regexp.MustCompile on panel data.
func TestGetNodeRuleSkipsInvalidPattern(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"mode":"reject","rules":[` +
			`{"id":1,"type":"reg","pattern":"valid\\.net"},` +
			`{"id":2,"type":"reg","pattern":"("},` +
			`{"id":3,"type":"domain","pattern":"plain.example.com"}]}}`))
	}))
	defer server.Close()

	client := New(&api.Config{APIHost: server.URL, Key: "k", NodeID: 7, NodeType: "V2ray"})
	ruleList, err := client.GetNodeRule()
	if err != nil {
		t.Fatalf("GetNodeRule failed: %v", err)
	}
	if len(*ruleList) != 1 || (*ruleList)[0].ID != 1 {
		t.Fatalf("got %+v, want only rule 1", *ruleList)
	}
}

// TestDeviceLimitFromNode keeps the node payload semantics of the old code while
// removing the unsynchronised write.
func TestDeviceLimitFromNode(t *testing.T) {
	client := New(&api.Config{APIHost: "http://127.0.0.1:1", Key: "k", NodeID: 7, NodeType: "V2ray"})
	client.setDeviceLimitFromNode(3)
	if got := client.deviceLimit(); got != 3 {
		t.Fatalf("deviceLimit() = %d, want 3", got)
	}
	client.setDeviceLimitFromNode(9)
	if got := client.deviceLimit(); got != 3 {
		t.Fatalf("deviceLimit() = %d, want the first value 3", got)
	}

	configured := New(&api.Config{APIHost: "http://127.0.0.1:1", Key: "k", NodeID: 7, NodeType: "V2ray", DeviceLimit: 5})
	configured.setDeviceLimitFromNode(9)
	if got := configured.deviceLimit(); got != 5 {
		t.Fatalf("configured device limit was overwritten: %d", got)
	}
}
