package newV2board

import (
	"encoding/json"
	"testing"

	"github.com/Jlz0/XrayX/api"
)

func newTestClient() *APIClient {
	return New(&api.Config{
		APIHost:  "http://127.0.0.1:1",
		Key:      "test-key",
		NodeID:   1,
		NodeType: "V2ray",
	})
}

// TestTlsSettingsXVerIsDecoded is the regression test for the vet finding
// "struct field xVer has json tag but is not exported": the panel value was
// never decoded, so every REALITY node got proxy_protocol_ver = 0.
func TestTlsSettingsXVerIsDecoded(t *testing.T) {
	payload := `{"server_port":443,"network":"tcp","tls":2,
		"tls_settings":{"server_port":"443","dest":"www.example.com","xver":2,
		"server_name":"www.example.com","private_key":"priv","short_id":"0123456789abcdef"}}`

	var server serverConfig
	if err := json.Unmarshal([]byte(payload), &server); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if server.VlessTlsSettings.XVer != 2 {
		t.Fatalf("XVer = %d, want 2 (the \"xver\" member was not decoded)",
			server.VlessTlsSettings.XVer)
	}

	client := newTestClient()
	nodeInfo, err := client.parseV2rayNodeResponse(&server)
	if err != nil {
		t.Fatalf("parse node response: %v", err)
	}
	if nodeInfo.REALITYConfig == nil {
		t.Fatal("reality config is nil")
	}
	if nodeInfo.REALITYConfig.ProxyProtocolVer != 2 {
		t.Fatalf("ProxyProtocolVer = %d, want 2", nodeInfo.REALITYConfig.ProxyProtocolVer)
	}
}

// TestGetNodeRuleBeforeNodeInfo pins the interface conversion panic of
// c.resp.Load().(*serverConfig) on a fresh client.
func TestGetNodeRuleBeforeNodeInfo(t *testing.T) {
	client := newTestClient()
	ruleList, err := client.GetNodeRule()
	if err != nil {
		t.Fatalf("GetNodeRule failed: %v", err)
	}
	if ruleList == nil || len(*ruleList) != 0 {
		t.Fatalf("got %v, want an empty rule list", ruleList)
	}
}

// TestGetNodeRuleSkipsInvalidPattern replaces regexp.MustCompile on panel data.
func TestGetNodeRuleSkipsInvalidPattern(t *testing.T) {
	client := newTestClient()
	client.resp.Store(&serverConfig{
		Routes: []route{
			{Action: "block", Match: []string{"valid\\.net"}},
			{Action: "block", Match: []string{"("}},
			{Action: "proxy", Match: []string{"ignored\\.net"}},
		},
	})

	ruleList, err := client.GetNodeRule()
	if err != nil {
		t.Fatalf("GetNodeRule failed: %v", err)
	}
	if len(*ruleList) != 1 {
		t.Fatalf("got %d rules, want 1: %+v", len(*ruleList), *ruleList)
	}
	if !(*ruleList)[0].Pattern.MatchString("valid.net") {
		t.Fatalf("unexpected pattern %s", (*ruleList)[0].Pattern)
	}
}
