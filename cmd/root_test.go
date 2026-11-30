package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const minimalConfig = `
Log:
  Level: warning
Nodes:
  - PanelType: "SSpanel"
    ApiConfig:
      ApiHost: "http://127.0.0.1:667"
      ApiKey: "test-key"
      NodeID: 1
      NodeType: V2ray
`

func writeConfig(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestResolveConfigPathRejectsMissingFile(t *testing.T) {
	_, err := resolveConfigPath(filepath.Join(t.TempDir(), "does-not-exist.yml"))
	if err == nil {
		t.Fatal("resolveConfigPath() = nil error for a missing file")
	}
	if !strings.Contains(err.Error(), "not readable") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestResolveConfigPathRejectsDirectory(t *testing.T) {
	dir := t.TempDir()
	if _, err := resolveConfigPath(dir); err == nil {
		t.Fatal("resolveConfigPath() = nil error for a directory")
	}
}

func TestResolveConfigPathSetsAssetLocations(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, "config.yml", minimalConfig)

	t.Setenv("XRAY_LOCATION_ASSET", "")
	t.Setenv("XRAY_LOCATION_CONFIG", "")

	resolved, err := resolveConfigPath(path)
	if err != nil {
		t.Fatalf("resolveConfigPath() = %v", err)
	}
	if resolved != path {
		t.Fatalf("resolved path = %q, want %q", resolved, path)
	}
	if got := os.Getenv("XRAY_LOCATION_ASSET"); got != dir {
		t.Fatalf("XRAY_LOCATION_ASSET = %q, want %q", got, dir)
	}
	if got := os.Getenv("XRAY_LOCATION_CONFIG"); got != dir {
		t.Fatalf("XRAY_LOCATION_CONFIG = %q, want %q", got, dir)
	}
}

func TestResolveConfigPathKeepsExplicitAssetLocation(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, "config.yml", minimalConfig)

	t.Setenv("XRAY_LOCATION_ASSET", "/custom/assets")
	if _, err := resolveConfigPath(path); err != nil {
		t.Fatalf("resolveConfigPath() = %v", err)
	}
	if got := os.Getenv("XRAY_LOCATION_ASSET"); got != "/custom/assets" {
		t.Fatalf("XRAY_LOCATION_ASSET was overwritten: %q", got)
	}
}

func TestResolveConfigPathHandlesWindowsStylePath(t *testing.T) {
	// Regression guard: the previous implementation used the slash-only path
	// helpers, which resolved a Windows path to "." and searched the wrong
	// directory.
	dir := t.TempDir()
	path := writeConfig(t, dir, "config.yml", minimalConfig)
	resolved, err := resolveConfigPath(path)
	if err != nil {
		t.Fatalf("resolveConfigPath(%q) = %v", path, err)
	}
	if filepath.Dir(resolved) != dir {
		t.Fatalf("resolved dir = %q, want %q", filepath.Dir(resolved), dir)
	}
}

func TestParseConfigFileAppliesDefaultsAndValidates(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, "config.yml", minimalConfig)

	cfg, err := parseConfigFile(path)
	if err != nil {
		t.Fatalf("parseConfigFile() = %v", err)
	}
	if cfg.Retry == nil || cfg.Retry.InitialInterval != 5 {
		t.Fatalf("defaults not applied: %+v", cfg.Retry)
	}
	if len(cfg.NodesConfig) != 1 || cfg.NodesConfig[0].PanelType != "SSpanel" {
		t.Fatalf("unexpected nodes: %+v", cfg.NodesConfig)
	}
}

func TestParseConfigFileRejectsEmptyNodeList(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, "config.yml", "Log:\n  Level: warning\n")

	_, err := parseConfigFile(path)
	if err == nil {
		t.Fatal("parseConfigFile() = nil error for a config without nodes")
	}
	if !strings.Contains(err.Error(), "no node configured") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseConfigFileRejectsUnknownPanelType(t *testing.T) {
	dir := t.TempDir()
	content := strings.Replace(minimalConfig, `"SSpanel"`, `"NotAPanel"`, 1)
	path := writeConfig(t, dir, "config.yml", content)

	_, err := parseConfigFile(path)
	if err == nil {
		t.Fatal("parseConfigFile() = nil error for an unknown panel type")
	}
	if !strings.Contains(err.Error(), "unsupported PanelType") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseConfigFileRejectsBrokenYAML(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, "config.yml", "Log: [unclosed\n")

	if _, err := parseConfigFile(path); err == nil {
		t.Fatal("parseConfigFile() = nil error for broken YAML")
	}
}

func TestParseConfigFileAcceptsExtensionlessFile(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, "xrayx-config", minimalConfig)

	cfg, err := parseConfigFile(path)
	if err != nil {
		t.Fatalf("parseConfigFile() = %v", err)
	}
	if len(cfg.NodesConfig) != 1 {
		t.Fatalf("unexpected nodes: %+v", cfg.NodesConfig)
	}
}

func TestParseConfigFileAcceptsExampleSuffix(t *testing.T) {
	// Release archives ship the sample configuration as config.yml, but users also
	// run config.yml.example directly; viper has no parser for ".example", so the
	// loader must fall back to YAML instead of failing with
	// `Unsupported Config Type "example"`.
	dir := t.TempDir()
	path := writeConfig(t, dir, "config.yml.example", minimalConfig)

	cfg, err := parseConfigFile(path)
	if err != nil {
		t.Fatalf("parseConfigFile() = %v", err)
	}
	if len(cfg.NodesConfig) != 1 {
		t.Fatalf("unexpected nodes: %+v", cfg.NodesConfig)
	}
}

func TestIsKnownConfigExt(t *testing.T) {
	for _, ext := range []string{".yml", ".YAML", ".json", ".toml"} {
		if !isKnownConfigExt(ext) {
			t.Errorf("isKnownConfigExt(%q) = false", ext)
		}
	}
	for _, ext := range []string{"", ".example", ".txt"} {
		if isKnownConfigExt(ext) {
			t.Errorf("isKnownConfigExt(%q) = true", ext)
		}
	}
}

func TestParseConfigFileKeepsXrayRConfigWorking(t *testing.T) {
	// A verbatim XrayR v0.9.x configuration must parse without edits.
	content := `
Log:
  Level: warning
DnsConfigPath: ./dns.json
RouteConfigPath: ./route.json
InboundConfigPath: ./custom_inbound.json
OutboundConfigPath: ./custom_outbound.json
ConnectionConfig:
  Handshake: 4
  ConnIdle: 30
  UplinkOnly: 2
  DownlinkOnly: 4
  BufferSize: 64
Nodes:
  - PanelType: "V2board"
    ApiConfig:
      ApiHost: "http://127.0.0.1:667"
      ApiKey: "123"
      NodeID: 41
      NodeType: V2ray
      Timeout: 30
      EnableVless: false
      VlessFlow: "xtls-rprx-vision"
      SpeedLimit: 0
      DeviceLimit: 0
    ControllerConfig:
      ListenIP: 0.0.0.0
      SendIP: 0.0.0.0
      UpdatePeriodic: 60
      EnableDNS: false
      DNSType: AsIs
      EnableProxyProtocol: false
      AutoSpeedLimitConfig:
        Limit: 0
        WarnTimes: 0
        LimitSpeed: 0
        LimitDuration: 0
      EnableFallback: false
      EnableREALITY: false
      CertConfig:
        CertMode: dns
        CertDomain: "node1.test.com"
        Provider: alidns
        Email: test@me.com
`
	dir := t.TempDir()
	path := writeConfig(t, dir, "config.yml", content)

	cfg, err := parseConfigFile(path)
	if err != nil {
		t.Fatalf("parseConfigFile() = %v, want nil for an XrayR configuration", err)
	}
	if cfg.NodesConfig[0].PanelType != "NewV2board" {
		t.Fatalf("PanelType = %q, want the canonical NewV2board", cfg.NodesConfig[0].PanelType)
	}
	if cfg.NodesConfig[0].ApiConfig.VlessFlow != "xtls-rprx-vision" {
		t.Fatalf("ApiConfig was not decoded: %+v", cfg.NodesConfig[0].ApiConfig)
	}
	if cfg.NodesConfig[0].ControllerConfig.CertConfig == nil {
		t.Fatal("CertConfig was not decoded")
	}
}
