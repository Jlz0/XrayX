package panel

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Jlz0/XrayX/api"
	"github.com/Jlz0/XrayX/api/bunpanel"
	"github.com/Jlz0/XrayX/api/gov2panel"
	"github.com/Jlz0/XrayX/api/newV2board"
	"github.com/Jlz0/XrayX/api/pmpanel"
	"github.com/Jlz0/XrayX/api/proxypanel"
	"github.com/Jlz0/XrayX/api/sspanel"
	"github.com/Jlz0/XrayX/api/v2raysocks"
)

// panelAdapter describes one supported panel backend.
//
// The registry keeps the "which panel type maps to which client" decision in one
// place instead of a switch inside the start path, so adding a panel does not
// touch lifecycle code. Aliases are the spellings that appear in real
// config.yml files in the wild and must keep working.
type panelAdapter struct {
	canonical string
	// aliases are matched case-insensitively.
	aliases []string
	// newClient builds the API client for one node.
	newClient func(cfg *api.Config) api.API
	// experimental marks adapters that are kept for compatibility but are not
	// covered by the regression suite (no maintenance upstream, few operators).
	// They still work; the runtime just says so once at startup.
	experimental bool
}

var panelAdapters = []panelAdapter{
	{canonical: "SSpanel", aliases: []string{"sspanel", "ss-panel", "sspanel-uim"}, newClient: func(cfg *api.Config) api.API { return sspanel.New(cfg) }},
	{canonical: "NewV2board", aliases: []string{"newv2board", "v2board"}, newClient: func(cfg *api.Config) api.API { return newV2board.New(cfg) }},
	{canonical: "PMpanel", aliases: []string{"pmpanel", "pm-panel"}, newClient: func(cfg *api.Config) api.API { return pmpanel.New(cfg) }, experimental: true},
	{canonical: "Proxypanel", aliases: []string{"proxypanel", "proxy-panel"}, newClient: func(cfg *api.Config) api.API { return proxypanel.New(cfg) }},
	{canonical: "V2RaySocks", aliases: []string{"v2raysocks", "v2ray-socks"}, newClient: func(cfg *api.Config) api.API { return v2raysocks.New(cfg) }},
	{canonical: "GoV2Panel", aliases: []string{"gov2panel", "go-v2panel"}, newClient: func(cfg *api.Config) api.API { return gov2panel.New(cfg) }, experimental: true},
	{canonical: "BunPanel", aliases: []string{"bunpanel", "bun-panel"}, newClient: func(cfg *api.Config) api.API { return bunpanel.New(cfg) }},
}

// SupportedPanelTypes lists the canonical panel type names.
func SupportedPanelTypes() []string {
	names := make([]string, 0, len(panelAdapters))
	for _, a := range panelAdapters {
		names = append(names, a.canonical)
	}
	sort.Strings(names)
	return names
}

// NormalizePanelType maps any accepted spelling to its canonical name.
//
// XrayR compared PanelType with a case-sensitive switch and killed the process
// on a typo ("v2board" vs "V2board"). Accepting the documented spellings and
// reporting one actionable error is both friendlier and safer.
func NormalizePanelType(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", fmt.Errorf("PanelType is required (supported: %s)", strings.Join(SupportedPanelTypes(), ", "))
	}
	lower := strings.ToLower(trimmed)
	for _, a := range panelAdapters {
		if lower == strings.ToLower(a.canonical) {
			return a.canonical, nil
		}
		for _, alias := range a.aliases {
			if lower == alias {
				return a.canonical, nil
			}
		}
	}
	// Accept any casing of the canonical name (e.g. "ssPanel").
	for _, a := range panelAdapters {
		if strings.EqualFold(trimmed, a.canonical) {
			return a.canonical, nil
		}
	}
	return "", fmt.Errorf("unsupported PanelType %q (supported: %s)", name, strings.Join(SupportedPanelTypes(), ", "))
}

// IsExperimentalPanelType reports whether a canonical panel type is marked
// experimental (supported, but outside the regression suite).
func IsExperimentalPanelType(name string) bool {
	canonical, err := NormalizePanelType(name)
	if err != nil {
		return false
	}
	for _, a := range panelAdapters {
		if a.canonical == canonical {
			return a.experimental
		}
	}
	return false
}

// newAPIClient builds the API client for a canonical panel type.
func newAPIClient(panelType string, cfg *api.Config) (api.API, error) {
	canonical, err := NormalizePanelType(panelType)
	if err != nil {
		return nil, err
	}
	for _, a := range panelAdapters {
		if a.canonical == canonical {
			return a.newClient(cfg), nil
		}
	}
	return nil, fmt.Errorf("no adapter registered for panel type %q", canonical)
}
