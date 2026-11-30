package pmpanel

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Jlz0/XrayX/api"
)

// TestGetUserListNullData pins the nil dereference fix: the old code unmarshalled
// into a `*[]UserResponse` and then dereferenced it, so a panel answering
// `"data": null` crashed the node.
func TestGetUserListNullData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ret":200,"data":null}`))
	}))
	defer server.Close()

	client := New(&api.Config{APIHost: server.URL, Key: "test-key", NodeID: 4, NodeType: "V2ray"})
	userList, err := client.GetUserList()
	if err != nil {
		t.Fatalf("GetUserList failed: %v", err)
	}
	if userList == nil || len(*userList) != 0 {
		t.Fatalf("got %v, want an empty user list", userList)
	}
}

// TestGetNodeInfoHTTP400 pins the status check fix: `> 400` let 400 through to
// the panel specific `ret` validation.
func TestGetNodeInfoHTTP400(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"ret":400,"data":null}`))
	}))
	defer server.Close()

	client := New(&api.Config{APIHost: server.URL, Key: "test-key", NodeID: 4, NodeType: "V2ray"})
	if _, err := client.GetNodeInfo(); err == nil {
		t.Fatal("HTTP 400 was treated as a successful node info response")
	}
}

// TestParseUserListResponseNil guards the exported helper.
func TestParseUserListResponseNil(t *testing.T) {
	client := New(&api.Config{APIHost: "http://127.0.0.1:1", Key: "test-key", NodeID: 4, NodeType: "V2ray"})
	if _, err := client.ParseUserListResponse(nil); err == nil {
		t.Fatal("nil user list response was accepted")
	}
}

// TestPanelNodeType covers the error path of the extracted node type mapping.
func TestPanelNodeType(t *testing.T) {
	client := New(&api.Config{APIHost: "http://127.0.0.1:1", Key: "test-key", NodeID: 4, NodeType: "Wireguard"})
	if _, err := client.panelNodeType(); err == nil {
		t.Fatal("unsupported node type was accepted")
	}
	client.NodeType = "Shadowsocks"
	if got, err := client.panelNodeType(); err != nil || got != "ss" {
		t.Fatalf("panelNodeType() = %q, %v", got, err)
	}
}
