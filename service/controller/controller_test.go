package controller_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/xtls/xray-core/app/dispatcher"
	"github.com/xtls/xray-core/app/proxyman"
	appstats "github.com/xtls/xray-core/app/stats"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/inbound"
	"github.com/xtls/xray-core/features/stats"
	"github.com/xtls/xray-core/infra/conf"

	"github.com/Jlz0/XrayX/api"
	"github.com/Jlz0/XrayX/app/mydispatcher"
	_ "github.com/Jlz0/XrayX/cmd/distro/all"
	"github.com/Jlz0/XrayX/common/mylego"
	"github.com/Jlz0/XrayX/internal/errs"
	. "github.com/Jlz0/XrayX/service/controller"
)

// fakeAPI is an in-memory panel client. It lets the tests exercise the whole
// controller lifecycle without a panel, which is what the old controller test
// could not do (it dialled a real panel and then blocked on os.Interrupt).
type fakeAPI struct {
	node     api.NodeInfo
	users    []api.UserInfo
	nodeErr  error
	usersErr error
}

func (f *fakeAPI) GetNodeInfo() (*api.NodeInfo, error) {
	if f.nodeErr != nil {
		return nil, f.nodeErr
	}
	node := f.node
	return &node, nil
}

func (f *fakeAPI) GetUserList() (*[]api.UserInfo, error) {
	if f.usersErr != nil {
		return nil, f.usersErr
	}
	users := make([]api.UserInfo, len(f.users))
	copy(users, f.users)
	return &users, nil
}

func (f *fakeAPI) ReportNodeStatus(*api.NodeStatus) error        { return nil }
func (f *fakeAPI) ReportNodeOnlineUsers(*[]api.OnlineUser) error { return nil }
func (f *fakeAPI) ReportUserTraffic(*[]api.UserTraffic) error    { return nil }
func (f *fakeAPI) ReportIllegal(*[]api.DetectResult) error       { return nil }
func (f *fakeAPI) GetNodeRule() (*[]api.DetectRule, error)       { return &[]api.DetectRule{}, nil }
func (f *fakeAPI) Describe() api.ClientInfo                      { return api.ClientInfo{NodeID: f.node.NodeID} }
func (f *fakeAPI) Debug()                                        {}

// testCore builds a core instance wired the same way panel.loadCore does: the
// custom dispatcher replaces the official one and provides the limiter and rule
// manager features the controller depends on.
func testCore(t *testing.T) *core.Instance {
	t.Helper()
	config := &core.Config{
		App: []*serial.TypedMessage{
			serial.ToTypedMessage((&conf.LogConfig{LogLevel: "warning"}).Build()),
			serial.ToTypedMessage(&dispatcher.Config{}),
			serial.ToTypedMessage(&mydispatcher.Config{}),
			serial.ToTypedMessage(&appstats.Config{}),
			serial.ToTypedMessage(&proxyman.InboundConfig{}),
			serial.ToTypedMessage(&proxyman.OutboundConfig{}),
		},
	}
	instance, err := core.New(config)
	if err != nil {
		t.Fatalf("create core instance: %v", err)
	}
	if err := instance.Start(); err != nil {
		t.Fatalf("start core instance: %v", err)
	}
	t.Cleanup(func() {
		if err := instance.Close(); err != nil {
			t.Logf("close core instance: %v", err)
		}
	})
	return instance
}

// freePort returns a port that is free at the moment of the call.
func freePort(t *testing.T) uint32 {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatalf("release port: %v", err)
	}
	return uint32(port)
}

func shadowsocksNode(t *testing.T) api.NodeInfo {
	return api.NodeInfo{
		NodeType:          "Shadowsocks",
		NodeID:            7,
		Port:              freePort(t),
		TransportProtocol: "tcp",
		CypherMethod:      "aes-256-gcm",
	}
}

func newController(t *testing.T, instance *core.Instance, client api.API, config *Config) *Controller {
	t.Helper()
	if config.UpdatePeriodic == 0 {
		config.UpdatePeriodic = 3600 // keep the monitors out of the way
	}
	return New(instance, client, config, "SSpanel")
}

// startController starts c, retrying with a fresh port when the reserved port was
// taken between freePort() and the actual bind. `go test ./...` runs packages in
// parallel, so another package can legitimately grab the port in that window.
func startController(t *testing.T, instance *core.Instance, client *fakeAPI, node *api.NodeInfo, config *Config) *Controller {
	t.Helper()
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		c := newController(t, instance, client, config)
		lastErr = c.Start()
		if lastErr == nil {
			return c
		}
		if !isPortConflict(lastErr) {
			t.Fatalf("Start() = %v", lastErr)
		}
		node.Port = freePort(t)
		client.node = *node
	}
	t.Fatalf("Start() kept failing on port conflicts: %v", lastErr)
	return nil
}

func isPortConflict(err error) bool {
	message := err.Error()
	return strings.Contains(message, "address already in use") ||
		strings.Contains(message, "Only one usage of each socket address")
}

func TestControllerStartAppliesNodeAndCloseRemovesIt(t *testing.T) {
	instance := testCore(t)
	node := shadowsocksNode(t)
	client := &fakeAPI{
		node: node,
		users: []api.UserInfo{
			{UID: 1, Email: "alice", Passwd: "secret-aes-256"},
			{UID: 2, Email: "bob", Passwd: "another-secret"},
		},
	}

	c := startController(t, instance, client, &node, &Config{ListenIP: "127.0.0.1", DisableGetRule: true})

	ibm := instance.GetFeature(inbound.ManagerType()).(inbound.Manager)
	tag := fmt.Sprintf("Shadowsocks_127.0.0.1_%d", node.Port)
	if _, err := ibm.GetHandler(context.Background(), tag); err != nil {
		t.Fatalf("inbound %q not registered after Start: %v", tag, err)
	}

	if err := c.Close(); err != nil {
		t.Fatalf("Close() = %v, want nil", err)
	}
	if _, err := ibm.GetHandler(context.Background(), tag); err == nil {
		t.Fatalf("inbound %q still registered after Close", tag)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close() = %v, want nil (must be idempotent)", err)
	}
}

func TestControllerStartTwiceIsIdempotent(t *testing.T) {
	instance := testCore(t)
	node := shadowsocksNode(t)
	client := &fakeAPI{node: node}

	c := startController(t, instance, client, &node, &Config{ListenIP: "127.0.0.1", DisableGetRule: true})
	defer func() { _ = c.Close() }()

	if err := c.Start(); err != nil {
		t.Fatalf("second Start() = %v, want nil", err)
	}
}

func TestControllerUnreachablePanelIsRetryable(t *testing.T) {
	instance := testCore(t)
	client := &fakeAPI{nodeErr: errors.New("dial tcp 127.0.0.1:667: connect: connection refused")}

	c := newController(t, instance, client, &Config{ListenIP: "127.0.0.1", DisableGetRule: true})
	err := c.Start()
	if err == nil {
		_ = c.Close()
		t.Fatal("Start() = nil, want a retryable error")
	}
	if !errs.IsRetryable(err) {
		t.Fatalf("Start() error must be retryable, got %v: %v", errs.ClassOf(err), err)
	}
}

func TestControllerInvalidNodeIsFatal(t *testing.T) {
	instance := testCore(t)
	client := &fakeAPI{node: api.NodeInfo{NodeType: "Wireguard", NodeID: 1, Port: freePort(t)}}

	c := newController(t, instance, client, &Config{ListenIP: "127.0.0.1", DisableGetRule: true})
	err := c.Start()
	if err == nil {
		_ = c.Close()
		t.Fatal("Start() = nil, want an error for an unsupported node type")
	}
	if errs.IsRetryable(err) {
		t.Fatalf("unsupported node type must be fatal, got retryable: %v", err)
	}
}

func TestControllerTLSWithoutCertConfigIsFatal(t *testing.T) {
	instance := testCore(t)
	client := &fakeAPI{node: api.NodeInfo{
		NodeType:          "Trojan",
		NodeID:            2,
		Port:              freePort(t),
		TransportProtocol: "tcp",
		EnableTLS:         true,
	}}

	c := newController(t, instance, client, &Config{ListenIP: "127.0.0.1", DisableGetRule: true})
	err := c.Start()
	if err == nil {
		_ = c.Close()
		t.Fatal("Start() = nil, want an error because CertConfig is missing")
	}
	if errs.IsRetryable(err) {
		t.Fatalf("missing certificate configuration must be fatal, got retryable: %v", err)
	}
}

func TestControllerZeroPortIsFatal(t *testing.T) {
	instance := testCore(t)
	client := &fakeAPI{node: api.NodeInfo{NodeType: "V2ray", NodeID: 3, Port: 0}}

	c := newController(t, instance, client, &Config{ListenIP: "127.0.0.1", DisableGetRule: true})
	err := c.Start()
	if err == nil {
		_ = c.Close()
		t.Fatal("Start() = nil, want an error for port 0")
	}
	if errs.IsRetryable(err) {
		t.Fatalf("port 0 must be a fatal configuration error, got retryable: %v", err)
	}
}

func TestControllerAppliesUserListWithoutTLS(t *testing.T) {
	instance := testCore(t)
	node := shadowsocksNode(t)
	client := &fakeAPI{
		node:  node,
		users: []api.UserInfo{{UID: 42, Email: "carol", Passwd: "key-material"}},
	}
	c := startController(t, instance, client, &node, &Config{ListenIP: "127.0.0.1", DisableGetRule: true})
	defer func() { _ = c.Close() }()

	// The controller registers a stats counter per user and direction; presence
	// of the counter is the observable proof that the user reached the inbound.
	stm := instance.GetFeature(stats.ManagerType()).(stats.Manager)
	tag := fmt.Sprintf("Shadowsocks_127.0.0.1_%d", node.Port)
	name := fmt.Sprintf("user>>>%s|carol|42>>>traffic>>>uplink", tag)
	if counter := stm.GetCounter(name); counter == nil {
		t.Fatalf("counter %q not registered, user was not applied", name)
	}
}

func TestInboundBuilderRequiresCertConfig(t *testing.T) {
	config := &Config{ListenIP: "127.0.0.1"}
	node := &api.NodeInfo{
		NodeType:          "V2ray",
		NodeID:            1,
		Port:              freePort(t),
		TransportProtocol: "tcp",
		EnableTLS:         true,
	}
	_, err := InboundBuilder(config, node, "tag-tls")
	if err == nil {
		t.Fatal("InboundBuilder() = nil error, want a missing-CertConfig error")
	}
}

func TestInboundBuilderTLSWithFileCert(t *testing.T) {
	dir := t.TempDir()
	certFile := dir + "/node.pem"
	keyFile := dir + "/node.key"
	if err := writeDummyPair(certFile, keyFile); err != nil {
		t.Fatalf("write certificate pair: %v", err)
	}

	config := &Config{
		ListenIP: "127.0.0.1",
		CertConfig: &mylego.CertConfig{
			CertMode:   "file",
			CertDomain: "node.test",
			CertFile:   certFile,
			KeyFile:    keyFile,
		},
	}
	node := &api.NodeInfo{
		NodeType:          "V2ray",
		NodeID:            1,
		Port:              freePort(t),
		TransportProtocol: "tcp",
		EnableTLS:         true,
	}
	if _, err := InboundBuilder(config, node, "tag-tls-file"); err != nil {
		t.Fatalf("InboundBuilder() = %v, want nil", err)
	}
}
