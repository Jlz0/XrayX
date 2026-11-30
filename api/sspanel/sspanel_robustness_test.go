package sspanel

import (
	"net/http"
	"net/http/httptest"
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

// TestParseV2rayNodeResponseTruncatedServerString pins the panic fix: the parser
// used to index serverConf[1] .. serverConf[5] directly.
func TestParseV2rayNodeResponseTruncatedServerString(t *testing.T) {
	client := newTestClient()
	for _, rawServerString := range []string{"", "example.com", "example.com;443", "example.com;443;0", "example.com;443;0;ws;tls"} {
		if _, err := client.ParseV2rayNodeResponse(&NodeInfoResponse{RawServerString: rawServerString}); err == nil {
			t.Fatalf("malformed server string %q was accepted", rawServerString)
		}
	}
}

// TestParseV2rayNodeResponseExtraConfig covers the `conf[1]` index panic on an
// extra config item without "=".
func TestParseV2rayNodeResponseExtraConfig(t *testing.T) {
	client := newTestClient()
	nodeInfo, err := client.ParseV2rayNodeResponse(&NodeInfoResponse{
		RawServerString: "example.com;443;0;ws;tls;path=/api?ed=2048|nokeyvalue|host=h.example.com|servicename=svc",
		SpeedLimit:      100,
	})
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if nodeInfo.Port != 443 {
		t.Fatalf("port = %d, want 443", nodeInfo.Port)
	}
	if nodeInfo.Path != "/api?ed=2048" {
		t.Fatalf("path = %q, want /api?ed=2048", nodeInfo.Path)
	}
	if nodeInfo.Host != "h.example.com" {
		t.Fatalf("host = %q, want h.example.com", nodeInfo.Host)
	}
	if nodeInfo.ServiceName != "svc" {
		t.Fatalf("servicename = %q, want svc", nodeInfo.ServiceName)
	}
	if !nodeInfo.EnableTLS || nodeInfo.TransportProtocol != "ws" {
		t.Fatalf("transport = %q tls = %v, want ws/true", nodeInfo.TransportProtocol, nodeInfo.EnableTLS)
	}
	if want := uint64((100 * 1000000) / 8); nodeInfo.SpeedLimit != want {
		t.Fatalf("speed limit = %d, want %d", nodeInfo.SpeedLimit, want)
	}
}

// TestParseTrojanNodeResponseShortPayload covers serverConf[1] on Trojan nodes:
// the payload only carries a host and port, the extra section is optional.
func TestParseTrojanNodeResponseShortPayload(t *testing.T) {
	client := newTestClient()
	client.NodeType = "Trojan"

	nodeInfo, err := client.ParseTrojanNodeResponse(&NodeInfoResponse{
		RawServerString: "gz.example.com;port=443#12345|host=hk.example.com",
	})
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if nodeInfo.Port != 12345 {
		t.Fatalf("port = %d, want 12345 (inside port)", nodeInfo.Port)
	}
	if nodeInfo.Host != "hk.example.com" {
		t.Fatalf("host = %q", nodeInfo.Host)
	}

	// no ";" at all: the transport section is simply absent
	if _, err := client.ParseTrojanNodeResponse(&NodeInfoResponse{RawServerString: "gz.example.com"}); err == nil {
		t.Fatal("payload without port was accepted")
	}
}

// TestParseSSPluginNodeResponseTruncated covers the same index panic.
func TestParseSSPluginNodeResponseTruncated(t *testing.T) {
	client := newTestClient()
	client.NodeType = "Shadowsocks-Plugin"
	if _, err := client.ParseSSPluginNodeResponse(&NodeInfoResponse{RawServerString: "example.com;8389"}); err == nil {
		t.Fatal("truncated server string was accepted")
	}
}

// TestParseUserListResponseNil guards the exported helper.
func TestParseUserListResponseNil(t *testing.T) {
	client := newTestClient()
	if _, err := client.ParseUserListResponse(nil); err == nil {
		t.Fatal("nil user list response was accepted")
	}
}

// TestParseSSNodeResponseUsesUserCipher pins the dead `method` variable fix: the
// node cipher used to stay empty, so the Shadowsocks inbound could not be built.
func TestParseSSNodeResponseUsesUserCipher(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ret":1,"data":[{"id":1,"passwd":"p","port":8388,"method":"aes-256-gcm","alive_ip":0}]}`))
	}))
	defer server.Close()

	client := New(&api.Config{APIHost: server.URL, Key: "test-key", NodeID: 1, NodeType: "Shadowsocks"})
	nodeInfo, err := client.ParseSSNodeResponse(&NodeInfoResponse{})
	if err != nil {
		t.Fatalf("ParseSSNodeResponse failed: %v", err)
	}
	if nodeInfo.CypherMethod != "aes-256-gcm" {
		t.Fatalf("CypherMethod = %q, want aes-256-gcm", nodeInfo.CypherMethod)
	}
	if nodeInfo.Port != 8388 {
		t.Fatalf("Port = %d, want 8388", nodeInfo.Port)
	}
}
