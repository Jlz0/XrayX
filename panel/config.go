package panel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"strings"

	"github.com/Jlz0/XrayX/api"
	"github.com/Jlz0/XrayX/service/controller"
)

// Config is the root configuration document of XrayX.
//
// The layout is compatible with XrayR v0.9.x: every key that existed there keeps
// its name, type and meaning, so an existing XrayR config.yml runs unchanged.
// XrayX-only knobs are optional and defaulted by ApplyDefaults, which keeps the
// compatibility promise of the v1.0.0 series ("new fields are opt-in only").
type Config struct {
	LogConfig          *LogConfig        `mapstructure:"Log"`
	DnsConfigPath      string            `mapstructure:"DnsConfigPath"`
	InboundConfigPath  string            `mapstructure:"InboundConfigPath"`
	OutboundConfigPath string            `mapstructure:"OutboundConfigPath"`
	RouteConfigPath    string            `mapstructure:"RouteConfigPath"`
	ConnectionConfig   *ConnectionConfig `mapstructure:"ConnectionConfig"`
	NodesConfig        []*NodesConfig    `mapstructure:"Nodes"`

	// Retry tunes how XrayX waits for a temporarily unreachable panel.
	// Optional; XrayR configurations leave it unset and get the defaults below.
	Retry *RetryConfig `mapstructure:"Retry"`

	// Observability enables the read-only status endpoint. Optional; when unset
	// (or Listen is empty) no management port is opened at all.
	Observability *ObservabilityConfig `mapstructure:"Observability"`
}

// NodesConfig describes one panel/node pair.
type NodesConfig struct {
	PanelType        string             `mapstructure:"PanelType"`
	ApiConfig        *api.Config        `mapstructure:"ApiConfig"`
	ControllerConfig *controller.Config `mapstructure:"ControllerConfig"`
}

// LogConfig configures XrayX-side logging and the Xray-core access/error logs.
type LogConfig struct {
	Level      string `mapstructure:"Level"`
	AccessPath string `mapstructure:"AccessPath"`
	ErrorPath  string `mapstructure:"ErrorPath"`
	// Format is an XrayX extension: "text" (default) or "json".
	Format string `mapstructure:"Format"`
}

// ConnectionConfig maps to Xray-core's policy levels.
type ConnectionConfig struct {
	Handshake    uint32 `mapstructure:"handshake"`
	ConnIdle     uint32 `mapstructure:"connIdle"`
	UplinkOnly   uint32 `mapstructure:"uplinkOnly"`
	DownlinkOnly uint32 `mapstructure:"downlinkOnly"`
	BufferSize   int32  `mapstructure:"bufferSize"`
}

// ObservabilityConfig configures the optional status/health endpoint.
//
// Endpoints: /healthz (liveness), /readyz (at least one node applied),
// /metrics (Prometheus text) and the configured status path (JSON snapshot).
type ObservabilityConfig struct {
	// Listen is a host:port pair, e.g. "127.0.0.1:8081". Empty disables the
	// endpoint. Binding to a non-loopback address exposes node identity
	// (panel host, node id, tags) and must be protected by the operator.
	Listen string `mapstructure:"Listen"`
	// Path is the JSON status document path. Default "/status".
	Path string `mapstructure:"Path"`
}

// RetryConfig bounds the exponential backoff used while a panel is unreachable.
//
// Both values are in seconds. A node that cannot reach its panel keeps its
// previously applied configuration; only the (re)load path backs off.
type RetryConfig struct {
	// InitialInterval is the first backoff delay. Default 5s.
	InitialInterval int `mapstructure:"InitialInterval"`
	// MaxInterval caps the backoff delay. Default 300s.
	MaxInterval int `mapstructure:"MaxInterval"`
}

// ApplyDefaults fills in every optional field with its documented default.
//
// It is idempotent and safe to call on a fresh Struct() produced by viper, which
// is how the reload path avoids inheriting stale values from a previous apply.
func (c *Config) ApplyDefaults() {
	if c.LogConfig == nil {
		c.LogConfig = getDefaultLogConfig()
	} else {
		def := getDefaultLogConfig()
		if c.LogConfig.Level == "" {
			c.LogConfig.Level = def.Level
		}
		if c.LogConfig.Format == "" {
			c.LogConfig.Format = def.Format
		}
	}
	if c.ConnectionConfig == nil {
		c.ConnectionConfig = getDefaultConnectionConfig()
	}
	if c.Observability != nil && c.Observability.Path == "" {
		c.Observability.Path = "/status"
	}
	if c.Retry == nil {
		c.Retry = getDefaultRetryConfig()
	} else {
		def := getDefaultRetryConfig()
		if c.Retry.InitialInterval <= 0 {
			c.Retry.InitialInterval = def.InitialInterval
		}
		if c.Retry.MaxInterval < c.Retry.InitialInterval {
			c.Retry.MaxInterval = def.MaxInterval
		}
	}
	for _, node := range c.NodesConfig {
		if node == nil {
			continue
		}
		if node.ControllerConfig == nil {
			def := getDefaultControllerConfig()
			node.ControllerConfig = &def
			continue
		}
		def := getDefaultControllerConfig()
		if node.ControllerConfig.ListenIP == "" {
			node.ControllerConfig.ListenIP = def.ListenIP
		}
		if node.ControllerConfig.UpdatePeriodic <= 0 {
			node.ControllerConfig.UpdatePeriodic = def.UpdatePeriodic
		}
		if node.ControllerConfig.DNSType == "" {
			node.ControllerConfig.DNSType = def.DNSType
		}
	}
}

// Validate rejects configurations that cannot possibly work. It performs only
// local checks (no panel I/O) so it can run before the running instance is
// touched: this is the first half of the "apply only what validates" invariant.
func (c *Config) Validate() error {
	if len(c.NodesConfig) == 0 {
		return fmt.Errorf("no node configured: the Nodes list is empty")
	}

	seen := make(map[string]int, len(c.NodesConfig))
	for i, node := range c.NodesConfig {
		if node == nil {
			return fmt.Errorf("Nodes[%d] is empty", i)
		}
		canonical, err := NormalizePanelType(node.PanelType)
		if err != nil {
			return fmt.Errorf("Nodes[%d]: %w", i, err)
		}
		node.PanelType = canonical

		if node.ApiConfig == nil {
			return fmt.Errorf("Nodes[%d] (%s): ApiConfig is required", i, canonical)
		}
		if strings.TrimSpace(node.ApiConfig.APIHost) == "" {
			return fmt.Errorf("Nodes[%d] (%s): ApiConfig.ApiHost is required", i, canonical)
		}
		if node.ApiConfig.NodeID <= 0 {
			return fmt.Errorf("Nodes[%d] (%s): ApiConfig.NodeID must be > 0", i, canonical)
		}
		if strings.TrimSpace(node.ApiConfig.NodeType) == "" {
			return fmt.Errorf("Nodes[%d] (%s): ApiConfig.NodeType is required", i, canonical)
		}
		if node.ControllerConfig != nil && node.ControllerConfig.ListenIP != "" {
			if net.ParseIP(node.ControllerConfig.ListenIP) == nil {
				return fmt.Errorf("Nodes[%d] (%s): ControllerConfig.ListenIP %q is not a valid IP address",
					i, canonical, node.ControllerConfig.ListenIP)
			}
		}

		key := fmt.Sprintf("%s|%s|%d", canonical, strings.ToLower(strings.TrimSuffix(node.ApiConfig.APIHost, "/")), node.ApiConfig.NodeID)
		if prev, dup := seen[key]; dup {
			return fmt.Errorf("Nodes[%d] and Nodes[%d] configure the same node (%s, node id %d)",
				prev, i, canonical, node.ApiConfig.NodeID)
		}
		seen[key] = i
	}

	if c.Observability != nil && c.Observability.Listen != "" {
		if _, _, err := net.SplitHostPort(c.Observability.Listen); err != nil {
			return fmt.Errorf("Observability.Listen %q must be a host:port pair: %w", c.Observability.Listen, err)
		}
		if !strings.HasPrefix(c.Observability.Path, "/") {
			return fmt.Errorf("Observability.Path %q must start with /", c.Observability.Path)
		}
	}

	if c.Retry != nil && c.Retry.InitialInterval > c.Retry.MaxInterval {
		return fmt.Errorf("Retry.InitialInterval (%ds) must not exceed Retry.MaxInterval (%ds)",
			c.Retry.InitialInterval, c.Retry.MaxInterval)
	}
	return nil
}

// equalTo reports whether two configurations are semantically identical.
//
// It is used by the hot-reload path to skip a restart when the file changed but
// the effective configuration did not (for example a comment edit). JSON is used
// as the canonical form because both structs are plain data with only scalar,
// slice and map fields.
func (c *Config) equalTo(other *Config) bool {
	if other == nil {
		return false
	}
	left, err := json.Marshal(c)
	if err != nil {
		return false
	}
	right, err := json.Marshal(other)
	if err != nil {
		return false
	}
	return bytes.Equal(left, right)
}
