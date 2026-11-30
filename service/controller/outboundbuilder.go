package controller

import (
	"encoding/json"
	"fmt"
	"net"

	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf"

	"github.com/Jlz0/XrayX/api"
)

// OutboundBuilder build freedom outbound config for addOutbound
func OutboundBuilder(config *Config, nodeInfo *api.NodeInfo, tag string) (*core.OutboundHandlerConfig, error) {
	outboundDetourConfig := &conf.OutboundDetourConfig{}
	outboundDetourConfig.Protocol = "freedom"
	outboundDetourConfig.Tag = tag

	// SendThrough is optional: an empty SendIP means "let the kernel choose",
	// which is what XrayR effectively did before as well. Passing an empty string
	// to Xray-core fails the build ("unable to send through"), so validate it here
	// instead of turning a partial config into an opaque error at apply time.
	if config.SendIP != "" {
		if net.ParseIP(config.SendIP) == nil {
			return nil, fmt.Errorf("ControllerConfig.SendIP %q is not a valid IP address", config.SendIP)
		}
		sendIP := config.SendIP
		outboundDetourConfig.SendThrough = &sendIP
	}

	// Freedom Protocol setting
	domainStrategy := "Asis"
	if config.EnableDNS {
		if config.DNSType != "" {
			domainStrategy = config.DNSType
		} else {
			domainStrategy = "UseIP"
		}
	}
	proxySetting := &conf.FreedomConfig{
		DomainStrategy: domainStrategy,
	}
	// Used for Shadowsocks-Plugin
	if nodeInfo.NodeType == "dokodemo-door" {
		proxySetting.Redirect = fmt.Sprintf("127.0.0.1:%d", nodeInfo.Port-1)
	}

	setting, err := json.Marshal(proxySetting)
	if err != nil {
		return nil, fmt.Errorf("marshal proxy %s config failed: %w", nodeInfo.NodeType, err)
	}
	raw := json.RawMessage(setting)
	outboundDetourConfig.Settings = &raw
	return outboundDetourConfig.Build()
}
