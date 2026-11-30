package panel

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"dario.cat/mergo"
	"github.com/r3labs/diff/v2"
	log "github.com/sirupsen/logrus"
	"github.com/xtls/xray-core/app/dispatcher"
	"github.com/xtls/xray-core/app/proxyman"
	"github.com/xtls/xray-core/app/stats"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf"

	"github.com/Jlz0/XrayX/api"
	"github.com/Jlz0/XrayX/app/mydispatcher"
	_ "github.com/Jlz0/XrayX/cmd/distro/all"
	"github.com/Jlz0/XrayX/internal/errs"
	"github.com/Jlz0/XrayX/internal/observability"
	"github.com/Jlz0/XrayX/service"
	"github.com/Jlz0/XrayX/service/controller"
)

// Panel owns the process-wide runtime: one Xray-core instance plus one
// controller service per configured node.
//
// Lifecycle rules (the "apply" invariant):
//   - A configuration is validated and the core instance is built before any
//     live state is touched.
//   - A node whose panel is temporarily unreachable does not take the process
//     down: it is queued for retry while the already applied configuration keeps
//     serving traffic.
//   - A hot reload either fully replaces the running instance or rolls back to
//     the previously applied configuration.
type Panel struct {
	access      sync.Mutex
	panelConfig *Config
	Server      *core.Instance
	Service     []service.Service
	Running     bool

	pending map[int]*pendingNode
	stopCh  chan struct{}
	workers sync.WaitGroup
	logger  *log.Entry

	// status is the read model served by the optional observability endpoint; it
	// has its own lock (see panel/status.go).
	status       statusState
	statusServer *observability.Server
}

// pendingNode is a node whose controller could not be started because its panel
// was unreachable. It keeps retrying in the background.
type pendingNode struct {
	index     int
	panelType string
	api       api.API
	config    *controller.Config
	attempts  int
}

// New returns a Panel that has not started yet.
func New(panelConfig *Config) *Panel {
	return &Panel{
		panelConfig: panelConfig,
		pending:     make(map[int]*pendingNode),
		logger:      log.WithField("component", "panel"),
	}
}

// Start validates the configuration and brings up the core instance and all
// node services. Errors are classified: fatal errors mean the configuration can
// never work and are returned to the caller (the process exits), while
// retryable errors put only the affected node into the retry queue.
func (p *Panel) Start() error {
	p.access.Lock()
	defer p.access.Unlock()
	if p.Running {
		return nil
	}
	return p.startLocked()
}

// Apply hot-reloads a new configuration.
//
// The new configuration is validated first; only then is the running instance
// stopped and rebuilt. If the rebuild fails, the previous configuration is
// started again (rollback). A failure of both directions is returned as a fatal
// error, because the process is left without a working instance.
func (p *Panel) Apply(newConfig *Config) error {
	p.access.Lock()
	defer p.access.Unlock()

	newConfig.ApplyDefaults()
	if err := newConfig.Validate(); err != nil {
		return errs.Fatal(fmt.Errorf("reject configuration: %w", err))
	}

	if p.panelConfig != nil && p.panelConfig.equalTo(newConfig) {
		p.logger.Info("configuration unchanged, reload skipped")
		return nil
	}

	previous := p.panelConfig
	p.logger.Info("applying new configuration")
	p.closeLocked()

	p.panelConfig = newConfig
	if err := p.startLocked(); err != nil {
		p.logger.Errorf("apply failed, rolling back to the previous configuration: %v", err)
		p.closeLocked()
		if previous == nil {
			return err
		}
		p.panelConfig = previous
		if rollbackErr := p.startLocked(); rollbackErr != nil {
			return errs.Fatal(fmt.Errorf("apply failed (%v) and rollback failed (%w)", err, rollbackErr))
		}
		return err
	}
	p.logger.Info("configuration applied")
	return nil
}

// Close stops every service, the retry workers and the core instance. It is
// idempotent and safe to call on a partially started panel.
func (p *Panel) Close() error {
	p.access.Lock()
	defer p.access.Unlock()
	p.closeLocked()
	return nil
}

// startLocked performs the actual bring-up; the caller holds p.access.
func (p *Panel) startLocked() error {
	cfg := p.panelConfig
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		return errs.Fatal(fmt.Errorf("invalid configuration: %w", err))
	}

	logger := p.logger.WithField("nodes", len(cfg.NodesConfig))
	logger.Info("starting XrayX runtime")
	p.resetStatus(len(cfg.NodesConfig))

	server, err := loadCore(cfg)
	if err != nil {
		return err
	}
	if err := server.Start(); err != nil {
		_ = server.Close()
		return errs.Fatal(fmt.Errorf("start xray-core instance: %w", err))
	}
	p.Server = server
	p.stopCh = make(chan struct{})
	p.pending = make(map[int]*pendingNode)

	for index, node := range cfg.NodesConfig {
		nodeLogger := logger.WithFields(log.Fields{
			"node_index": index,
			"panel_type": node.PanelType,
			"panel_host": node.ApiConfig.APIHost,
			"node_id":    node.ApiConfig.NodeID,
		})

		client, err := newAPIClient(node.PanelType, node.ApiConfig)
		if err != nil {
			p.closeLocked()
			return errs.Fatal(fmt.Errorf("%v", err))
		}
		controllerConfig, err := mergeControllerConfig(node)
		if err != nil {
			p.closeLocked()
			return err
		}

		p.setNodeIdentity(index, node.PanelType, node.ApiConfig.APIHost, node.ApiConfig.NodeID, "")
		if IsExperimentalPanelType(node.PanelType) {
			nodeLogger.Warnf("panel type %s is marked experimental: it is kept for compatibility but is not covered by the regression suite", node.PanelType)
		}

		svc := controller.New(server, client, controllerConfig, node.PanelType)
		if err := svc.Start(); err != nil {
			if errs.IsRetryable(err) {
				nodeLogger.Warnf("panel is unreachable, node queued for retry: %v", err)
				p.pending[index] = &pendingNode{
					index:     index,
					panelType: node.PanelType,
					api:       client,
					config:    controllerConfig,
				}
				p.setNodePending(index, err)
				continue
			}
			_ = svc.Close()
			p.setNodeFailed(index, err)
			p.closeLocked()
			return errs.Fatal(fmt.Errorf("start node %d (%s): %w", index, node.PanelType, err))
		}
		p.Service = append(p.Service, svc)
		p.setNodeRunning(index, svc.NodeTag())
		nodeLogger.Info("node started")
	}

	p.Running = true
	p.setRuntimeRunning(true)
	p.startStatusServerLocked()
	if len(p.pending) > 0 {
		p.startRetryWorkerLocked()
	}
	logger.Infof("XrayX runtime started (%d node(s) active, %d waiting for panel)", len(p.Service), len(p.pending))
	return nil
}

// closeLocked tears down everything that startLocked created; the caller holds
// p.access. Errors are logged, never escalated: shutdown must always finish.
func (p *Panel) closeLocked() {
	if p.stopCh != nil {
		close(p.stopCh)
		p.stopCh = nil
	}
	p.workers.Wait()

	for i := len(p.Service) - 1; i >= 0; i-- {
		if err := p.Service[i].Close(); err != nil {
			p.logger.Errorf("close node service: %v", err)
		}
	}
	p.Service = nil
	p.pending = make(map[int]*pendingNode)

	if p.Server != nil {
		if err := p.Server.Close(); err != nil {
			p.logger.Errorf("close xray-core instance: %v", err)
		}
		p.Server = nil
	}
	if p.statusServer != nil {
		if err := p.statusServer.Close(); err != nil {
			p.logger.Errorf("close status endpoint: %v", err)
		}
		p.statusServer = nil
	}
	p.Running = false
	p.setRuntimeRunning(false)
}

// startStatusServerLocked starts the optional observability endpoint. A bind
// failure is logged but not fatal: the endpoint is auxiliary, the proxy must
// keep serving.
func (p *Panel) startStatusServerLocked() {
	cfg := p.panelConfig.Observability
	if cfg == nil || cfg.Listen == "" {
		return
	}
	server := observability.New(p.Status)
	if err := server.Start(cfg.Listen, cfg.Path); err != nil {
		p.logger.Errorf("status endpoint disabled: %v", err)
		return
	}
	p.statusServer = server
}

// startRetryWorkerLocked launches the background panel-retry worker. The caller
// holds p.access.
func (p *Panel) startRetryWorkerLocked() {
	stopCh := p.stopCh
	p.workers.Add(1)
	go func() {
		defer p.workers.Done()
		p.retryLoop(stopCh)
	}()
}

// retryLoop retries pending nodes with exponential backoff until the panel
// answers, the node reports a fatal error, or the panel shuts down.
func (p *Panel) retryLoop(stopCh chan struct{}) {
	initial := time.Duration(p.panelConfig.Retry.InitialInterval) * time.Second
	maxInterval := time.Duration(p.panelConfig.Retry.MaxInterval) * time.Second
	if initial <= 0 {
		initial = 5 * time.Second
	}
	if maxInterval < initial {
		maxInterval = initial
	}

	for {
		select {
		case <-stopCh:
			return
		case <-time.After(initial):
		}

		p.access.Lock()
		if p.stopCh == nil || p.stopCh != stopCh {
			p.access.Unlock()
			return
		}
		nodes := make([]*pendingNode, 0, len(p.pending))
		for _, node := range p.pending {
			nodes = append(nodes, node)
		}
		server := p.Server
		p.access.Unlock()

		for _, node := range nodes {
			if server == nil {
				return
			}
			node.attempts++
			logger := p.logger.WithFields(log.Fields{
				"node_index": node.index,
				"panel_type": node.panelType,
				"attempt":    node.attempts,
			})
			svc := controller.New(server, node.api, node.config, node.panelType)
			err := svc.Start()
			if err == nil {
				p.access.Lock()
				delete(p.pending, node.index)
				p.Service = append(p.Service, svc)
				p.access.Unlock()
				p.setNodeRunning(node.index, svc.NodeTag())
				logger.Info("node started after retry")
				continue
			}
			_ = svc.Close()
			if errs.IsRetryable(err) {
				p.setNodePending(node.index, err)
				logger.Warnf("panel still unreachable, will retry: %v", err)
				continue
			}
			p.access.Lock()
			delete(p.pending, node.index)
			p.access.Unlock()
			p.setNodeFailed(node.index, err)
			logger.Errorf("node gave up after a fatal error (fix the configuration and reload): %v", err)
		}

		if initial *= 2; initial > maxInterval {
			initial = maxInterval
		}
	}
}

// loadCore builds the Xray-core instance from the XrayX configuration. Every
// failure here is fatal: a core that cannot be constructed cannot serve traffic.
func loadCore(cfg *Config) (*core.Instance, error) {
	// Log config
	logConfig := getDefaultLogConfig()
	if cfg.LogConfig != nil {
		if _, err := diff.Merge(logConfig, cfg.LogConfig, logConfig); err != nil {
			return nil, errs.Fatal(fmt.Errorf("merge Log config: %w", err))
		}
	}
	coreLogConfig := &conf.LogConfig{
		LogLevel:  logConfig.Level,
		AccessLog: logConfig.AccessPath,
		ErrorLog:  logConfig.ErrorPath,
	}

	// DNS config
	coreDnsConfig := &conf.DNSConfig{}
	if cfg.DnsConfigPath != "" {
		if err := readJSONFile(cfg.DnsConfigPath, coreDnsConfig, "DNS config"); err != nil {
			return nil, err
		}
	}
	dnsConfig, err := coreDnsConfig.Build()
	if err != nil {
		return nil, errs.Fatal(fmt.Errorf("build DNS config (see https://xtls.github.io/config/dns.html): %w", err))
	}

	// Routing config
	coreRouterConfig := &conf.RouterConfig{}
	if cfg.RouteConfigPath != "" {
		if err := readJSONFile(cfg.RouteConfigPath, coreRouterConfig, "routing config"); err != nil {
			return nil, err
		}
	}
	routeConfig, err := coreRouterConfig.Build()
	if err != nil {
		return nil, errs.Fatal(fmt.Errorf("build routing config (see https://xtls.github.io/config/routing.html): %w", err))
	}

	// Custom inbound config
	var coreCustomInboundConfig []conf.InboundDetourConfig
	if cfg.InboundConfigPath != "" {
		if err := readJSONFile(cfg.InboundConfigPath, &coreCustomInboundConfig, "custom inbound config"); err != nil {
			return nil, err
		}
	}
	inBoundConfig := make([]*core.InboundHandlerConfig, 0, len(coreCustomInboundConfig))
	for _, inboundConfig := range coreCustomInboundConfig {
		built, err := inboundConfig.Build()
		if err != nil {
			return nil, errs.Fatal(fmt.Errorf("build custom inbound config (see https://xtls.github.io/config/inbound.html): %w", err))
		}
		inBoundConfig = append(inBoundConfig, built)
	}

	// Custom outbound config
	var coreCustomOutboundConfig []conf.OutboundDetourConfig
	if cfg.OutboundConfigPath != "" {
		if err := readJSONFile(cfg.OutboundConfigPath, &coreCustomOutboundConfig, "custom outbound config"); err != nil {
			return nil, err
		}
	}
	outBoundConfig := make([]*core.OutboundHandlerConfig, 0, len(coreCustomOutboundConfig))
	for _, outboundConfig := range coreCustomOutboundConfig {
		built, err := outboundConfig.Build()
		if err != nil {
			return nil, errs.Fatal(fmt.Errorf("build custom outbound config (see https://xtls.github.io/config/outbound.html): %w", err))
		}
		outBoundConfig = append(outBoundConfig, built)
	}

	// Policy config
	corePolicyConfig := &conf.PolicyConfig{
		Levels: map[uint32]*conf.Policy{0: parseConnectionConfig(cfg.ConnectionConfig)},
	}
	policyConfig, err := corePolicyConfig.Build()
	if err != nil {
		return nil, errs.Fatal(fmt.Errorf("build policy config: %w", err))
	}

	config := &core.Config{
		App: []*serial.TypedMessage{
			serial.ToTypedMessage(coreLogConfig.Build()),
			serial.ToTypedMessage(&dispatcher.Config{}),
			serial.ToTypedMessage(&mydispatcher.Config{}),
			serial.ToTypedMessage(&stats.Config{}),
			serial.ToTypedMessage(&proxyman.InboundConfig{}),
			serial.ToTypedMessage(&proxyman.OutboundConfig{}),
			serial.ToTypedMessage(policyConfig),
			serial.ToTypedMessage(dnsConfig),
			serial.ToTypedMessage(routeConfig),
		},
		Inbound:  inBoundConfig,
		Outbound: outBoundConfig,
	}
	server, err := core.New(config)
	if err != nil {
		return nil, errs.Fatal(fmt.Errorf("create xray-core instance: %w", err))
	}
	return server, nil
}

// readJSONFile decodes path into dst, reporting the file and purpose on failure.
func readJSONFile(path string, dst any, what string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return errs.Fatal(fmt.Errorf("read %s at %q: %w", what, path, err))
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return errs.Fatal(fmt.Errorf("parse %s at %q: %w", what, path, err))
	}
	return nil
}

// mergeControllerConfig applies the documented defaults to a node's controller
// configuration, then overrides them with the user's values.
func mergeControllerConfig(node *NodesConfig) (*controller.Config, error) {
	merged := getDefaultControllerConfig()
	if node != nil && node.ControllerConfig != nil {
		if err := mergo.Merge(&merged, node.ControllerConfig, mergo.WithOverride); err != nil {
			return nil, errs.Fatal(fmt.Errorf("merge ControllerConfig: %w", err))
		}
	}
	return &merged, nil
}

// parseConnectionConfig builds the Xray-core level-0 policy from config.
func parseConnectionConfig(c *ConnectionConfig) *conf.Policy {
	connectionConfig := getDefaultConnectionConfig()
	if c != nil {
		if _, err := diff.Merge(connectionConfig, c, connectionConfig); err != nil {
			log.Warnf("read ConnectionConfig failed, using defaults: %v", err)
		}
	}
	return &conf.Policy{
		StatsUserUplink:   true,
		StatsUserDownlink: true,
		Handshake:         &connectionConfig.Handshake,
		ConnectionIdle:    &connectionConfig.ConnIdle,
		UplinkOnly:        &connectionConfig.UplinkOnly,
		DownlinkOnly:      &connectionConfig.DownlinkOnly,
		BufferSize:        &connectionConfig.BufferSize,
	}
}
