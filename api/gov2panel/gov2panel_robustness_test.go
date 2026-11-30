package gov2panel

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Jlz0/XrayX/api"
)

func newTestClient(apiHost string) *APIClient {
	return New(&api.Config{APIHost: apiHost, Key: "test-key", NodeID: 1, NodeType: "V2ray"})
}

// TestReportUserTrafficInvalidJSON pins the swallowed error fix: gjson.New never
// returns nil, so an HTML error page used to produce `code == 0`, i.e. "success",
// and the controller cleared the traffic counters.
func TestReportUserTrafficInvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body>502 Bad Gateway</body></html>"))
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	traffic := []api.UserTraffic{{UID: 1, Upload: 10, Download: 20}}
	if err := client.ReportUserTraffic(&traffic); err == nil {
		t.Fatal("an unparsable panel answer was reported as success")
	}
}

// TestReportUserTrafficHTTPError covers the missing status code validation.
func TestReportUserTrafficHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	traffic := []api.UserTraffic{{UID: 1, Upload: 10, Download: 20}}
	if err := client.ReportUserTraffic(&traffic); err == nil {
		t.Fatal("HTTP 502 was reported as success")
	}
}

// TestSendRequestPanelError covers the panel level error code.
func TestSendRequestPanelError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":1,"message":"invalid token"}`))
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	if _, err := client.GetNodeInfo(); err == nil {
		t.Fatal("panel error code was ignored")
	}
}

// TestGetUserListNullUsers covers the unchecked Scan result and the nil user
// element panic.
func TestGetUserListNullUsers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"data":{"users":[null,{"id":7,"uuid":"u-7","speed_limit":0}]}}`))
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	userList, err := client.GetUserList()
	if err != nil {
		t.Fatalf("GetUserList failed: %v", err)
	}
	if len(*userList) != 1 || (*userList)[0].UID != 7 {
		t.Fatalf("got %+v, want a single user with UID 7", *userList)
	}
}

// TestNewCopiesSpeedLimit pins the missing config assignment: the field was
// never filled, so `if c.SpeedLimit > 0` was dead code for this panel.
func TestNewCopiesSpeedLimit(t *testing.T) {
	client := New(&api.Config{
		APIHost: "http://127.0.0.1:1", Key: "test-key", NodeID: 1,
		NodeType: "V2ray", SpeedLimit: 42.5,
	})
	if client.SpeedLimit != 42.5 {
		t.Fatalf("SpeedLimit = %v, want 42.5", client.SpeedLimit)
	}
}
