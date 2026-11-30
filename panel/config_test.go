package panel

import (
	"strings"
	"testing"

	"github.com/Jlz0/XrayX/api"
	"github.com/Jlz0/XrayX/service/controller"
)

func validNode() *NodesConfig {
	return &NodesConfig{
		PanelType: "SSpanel",
		ApiConfig: &api.Config{
			APIHost:  "https://panel.example.com",
			NodeID:   1,
			NodeType: "V2ray",
		},
	}
}

func newValidConfig() *Config {
	return &Config{NodesConfig: []*NodesConfig{validNode()}}
}

func TestApplyDefaultsFillsOptionalFields(t *testing.T) {
	cfg := newValidConfig()
	cfg.ApplyDefaults()

	if cfg.LogConfig == nil || cfg.LogConfig.Level != "none" || cfg.LogConfig.Format != "text" {
		t.Fatalf("LogConfig defaults not applied: %+v", cfg.LogConfig)
	}
	if cfg.ConnectionConfig == nil || cfg.ConnectionConfig.BufferSize != 64 {
		t.Fatalf("ConnectionConfig defaults not applied: %+v", cfg.ConnectionConfig)
	}
	if cfg.Retry == nil || cfg.Retry.InitialInterval != 5 || cfg.Retry.MaxInterval != 300 {
		t.Fatalf("Retry defaults not applied: %+v", cfg.Retry)
	}
	node := cfg.NodesConfig[0]
	if node.ControllerConfig == nil || node.ControllerConfig.UpdatePeriodic != 60 || node.ControllerConfig.ListenIP != "0.0.0.0" {
		t.Fatalf("ControllerConfig defaults not applied: %+v", node.ControllerConfig)
	}
}

func TestApplyDefaultsIsIdempotent(t *testing.T) {
	cfg := newValidConfig()
	cfg.ApplyDefaults()
	first := *cfg.Retry
	cfg.ApplyDefaults()
	if *cfg.Retry != first {
		t.Fatalf("ApplyDefaults changed Retry on the second call: %+v -> %+v", first, *cfg.Retry)
	}
}

func TestValidateRejects(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Config)
		wantSub string
	}{
		{"no nodes", func(c *Config) { c.NodesConfig = nil }, "no node configured"},
		{"nil node", func(c *Config) { c.NodesConfig = append(c.NodesConfig, nil) }, "is empty"},
		{"empty panel type", func(c *Config) { c.NodesConfig[0].PanelType = "" }, "PanelType is required"},
		{"unknown panel type", func(c *Config) { c.NodesConfig[0].PanelType = "Nope" }, "unsupported PanelType"},
		{"missing api config", func(c *Config) { c.NodesConfig[0].ApiConfig = nil }, "ApiConfig is required"},
		{"missing host", func(c *Config) { c.NodesConfig[0].ApiConfig.APIHost = " " }, "ApiHost is required"},
		{"bad node id", func(c *Config) { c.NodesConfig[0].ApiConfig.NodeID = 0 }, "NodeID must be > 0"},
		{"missing node type", func(c *Config) { c.NodesConfig[0].ApiConfig.NodeType = "" }, "NodeType is required"},
		{"bad listen ip", func(c *Config) {
			c.NodesConfig[0].ControllerConfig = &controller.Config{ListenIP: "not-an-ip"}
		}, "is not a valid IP address"},
		{"duplicate node", func(c *Config) {
			c.NodesConfig = append(c.NodesConfig, validNode())
		}, "configure the same node"},
		{"bad retry bounds", func(c *Config) {
			c.Retry = &RetryConfig{InitialInterval: 100, MaxInterval: 10}
		}, "must not exceed"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := newValidConfig()
			cfg.ApplyDefaults()
			tc.mutate(cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("Validate() = nil, want an error containing %q", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("Validate() = %q, want it to mention %q", err, tc.wantSub)
			}
		})
	}
}

func TestValidateAcceptsXrayRConfigShape(t *testing.T) {
	// Shape of an unchanged XrayR config.yml: no Retry block, no Log.Format, no
	// ControllerConfig defaults filled in by hand.
	cfg := &Config{
		LogConfig:          &LogConfig{Level: "warning"},
		DnsConfigPath:      "dns.json",
		InboundConfigPath:  "custom_inbound.json",
		OutboundConfigPath: "custom_outbound.json",
		RouteConfigPath:    "route.json",
		ConnectionConfig:   &ConnectionConfig{Handshake: 4, ConnIdle: 30, UplinkOnly: 2, DownlinkOnly: 4, BufferSize: 64},
		NodesConfig: []*NodesConfig{{
			PanelType:        "NewV2board",
			ApiConfig:        &api.Config{APIHost: "http://127.0.0.1:667", Key: "k", NodeID: 41, NodeType: "V2ray"},
			ControllerConfig: &controller.Config{ListenIP: "0.0.0.0", SendIP: "0.0.0.0", UpdatePeriodic: 60, DNSType: "AsIs"},
		}},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil for an unchanged XrayR configuration", err)
	}
	if cfg.NodesConfig[0].PanelType != "NewV2board" {
		t.Fatalf("PanelType was normalised to %q", cfg.NodesConfig[0].PanelType)
	}
}

func TestNormalizePanelType(t *testing.T) {
	cases := map[string]string{
		"SSpanel":    "SSpanel",
		"sspanel":    "SSpanel",
		"ss-panel":   "SSpanel",
		"V2board":    "NewV2board",
		"v2board":    "NewV2board",
		"NewV2board": "NewV2board",
		"pmPanel":    "PMpanel",
		"Proxypanel": "Proxypanel",
		"v2raysocks": "V2RaySocks",
		"GoV2Panel":  "GoV2Panel",
		"bun-panel":  "BunPanel",
	}
	for input, want := range cases {
		got, err := NormalizePanelType(input)
		if err != nil {
			t.Fatalf("NormalizePanelType(%q) = error %v", input, err)
		}
		if got != want {
			t.Fatalf("NormalizePanelType(%q) = %q, want %q", input, got, want)
		}
	}
	if _, err := NormalizePanelType("nope"); err == nil {
		t.Fatal("NormalizePanelType(\"nope\") = nil error")
	}
	if _, err := NormalizePanelType(""); err == nil {
		t.Fatal("NormalizePanelType(\"\") = nil error")
	}
}

func TestSupportedPanelTypesCoversAdapters(t *testing.T) {
	types := SupportedPanelTypes()
	if len(types) != 7 {
		t.Fatalf("SupportedPanelTypes() = %v, want 7 adapters", types)
	}
	for _, want := range []string{"SSpanel", "NewV2board", "PMpanel", "Proxypanel", "V2RaySocks", "GoV2Panel", "BunPanel"} {
		found := false
		for _, got := range types {
			if got == want {
				found = true
			}
		}
		if !found {
			t.Errorf("SupportedPanelTypes() is missing %q: %v", want, types)
		}
	}
}

func TestExperimentalPanelTypes(t *testing.T) {
	for _, name := range []string{"PMpanel", "pmpanel", "GoV2Panel", "go-v2panel"} {
		if !IsExperimentalPanelType(name) {
			t.Errorf("IsExperimentalPanelType(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"SSpanel", "NewV2board", "V2RaySocks", "BunPanel", "Proxypanel", "unknown"} {
		if IsExperimentalPanelType(name) {
			t.Errorf("IsExperimentalPanelType(%q) = true, want false", name)
		}
	}
}

func TestNewAPIClientRejectsUnknownType(t *testing.T) {
	if _, err := newAPIClient("unknown", &api.Config{}); err == nil {
		t.Fatal("newAPIClient(\"unknown\") = nil error")
	}
	client, err := newAPIClient("v2board", &api.Config{APIHost: "http://127.0.0.1:1", NodeID: 1, NodeType: "V2ray"})
	if err != nil || client == nil {
		t.Fatalf("newAPIClient(v2board) = %v, %v", client, err)
	}
}

func TestEqualToDetectsChanges(t *testing.T) {
	left := newValidConfig()
	left.ApplyDefaults()
	right := newValidConfig()
	right.ApplyDefaults()

	if !left.equalTo(right) {
		t.Fatal("equalTo() = false for two identical configurations")
	}
	if left.equalTo(nil) {
		t.Fatal("equalTo(nil) = true")
	}
	right.NodesConfig[0].ApiConfig.NodeID = 2
	if left.equalTo(right) {
		t.Fatal("equalTo() = true after a semantic change")
	}
}
