package v2raysocks

import (
	"testing"

	"github.com/bitly/go-simplejson"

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

// TestGetNodeRuleWithoutConfig pins the nil dereference fix: GetNodeRule used to
// call ConfigResp.Get(...) on a nil *simplejson.Json whenever GetNodeInfo had not
// succeeded yet.
func TestGetNodeRuleWithoutConfig(t *testing.T) {
	client := newTestClient()
	ruleList, err := client.GetNodeRule()
	if err != nil {
		t.Fatalf("GetNodeRule failed: %v", err)
	}
	if ruleList == nil {
		t.Fatal("GetNodeRule returned a nil rule list")
	}
	if len(*ruleList) != 0 {
		t.Fatalf("got %d rules, want 0", len(*ruleList))
	}
}

// TestParseNodeResponseWithoutInbounds pins the index/type assertion panic of the
// three node parsers.
func TestParseNodeResponseWithoutInbounds(t *testing.T) {
	client := newTestClient()

	empty, err := simplejson.NewJson([]byte(`{"inbounds":[]}`))
	if err != nil {
		t.Fatalf("build json: %v", err)
	}
	if _, err := client.ParseV2rayNodeResponse(empty); err == nil {
		t.Fatal("config without inbounds was accepted by ParseV2rayNodeResponse")
	}
	if _, err := client.ParseTrojanNodeResponse(empty); err == nil {
		t.Fatal("config without inbounds was accepted by ParseTrojanNodeResponse")
	}
	if _, err := client.ParseSSNodeResponse(empty); err == nil {
		t.Fatal("config without inbounds was accepted by ParseSSNodeResponse")
	}

	notAnObject, err := simplejson.NewJson([]byte(`{"inbounds":["oops"]}`))
	if err != nil {
		t.Fatalf("build json: %v", err)
	}
	if _, err := client.ParseV2rayNodeResponse(notAnObject); err == nil {
		t.Fatal("non object inbound was accepted")
	}

	if _, err := client.ParseV2rayNodeResponse(nil); err == nil {
		t.Fatal("nil config response was accepted")
	}
}

// TestParseV2rayNodeResponseReality ensures the happy path still maps the config.
func TestParseV2rayNodeResponseReality(t *testing.T) {
	client := newTestClient()
	raw := `{"inbounds":[{"port":443,"protocol":"vless","settings":{"clients":[]},` +
		`"streamSettings":{"network":"tcp","security":"reality","realitySettings":` +
		`{"dest":"www.example.com:443","xver":1,"serverNames":["www.example.com"],` +
		`"privateKey":"priv","shortIds":["0123456789abcdef"]}}}]}`

	parsed, err := simplejson.NewJson([]byte(raw))
	if err != nil {
		t.Fatalf("build json: %v", err)
	}
	nodeInfo, err := client.ParseV2rayNodeResponse(parsed)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if nodeInfo.Port != 443 || !nodeInfo.EnableREALITY || !nodeInfo.EnableVless {
		t.Fatalf("unexpected node info: %+v", nodeInfo)
	}
	if nodeInfo.REALITYConfig == nil || nodeInfo.REALITYConfig.ProxyProtocolVer != 1 {
		t.Fatalf("reality config = %+v", nodeInfo.REALITYConfig)
	}
}
