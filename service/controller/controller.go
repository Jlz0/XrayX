package controller

import (
	"fmt"
	"reflect"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
	"github.com/xtls/xray-core/common/task"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/inbound"
	"github.com/xtls/xray-core/features/outbound"
	"github.com/xtls/xray-core/features/policy"
	"github.com/xtls/xray-core/features/stats"

	"github.com/Jlz0/XrayX/api"
	"github.com/Jlz0/XrayX/app/mydispatcher"
	"github.com/Jlz0/XrayX/common/mylego"
	"github.com/Jlz0/XrayX/common/serverstatus"
	"github.com/Jlz0/XrayX/internal/errs"
)

// LimitInfo remembers the temporary speed limit applied to a user.
type LimitInfo struct {
	end               int64
	currentSpeedLimit int
	originSpeedLimit  uint64
}

// periodicTask is one background loop of a controller.
type periodicTask struct {
	tag string
	*task.Periodic
}

// Controller drives one panel node: it fetches node/user configuration from the
// panel, translates it into Xray-core handlers and reports traffic and status
// back to the panel.
//
// Concurrency model:
//   - lifecycle (Start/Close) is serialised by lifeMu;
//   - applies (node changes) are serialised by applyMu so two monitors can never
//     interleave a remove/add pair;
//   - the applied node state (nodeInfo, tag, plan, userList) is published under
//     stateMu and read through snapshots, so a reader always observes one
//     complete state instead of a half-applied one.
type Controller struct {
	server    *core.Instance
	config    *Config
	apiClient api.API
	panelType string

	lifeMu  sync.Mutex
	applyMu sync.Mutex
	stateMu sync.RWMutex

	nodeInfo *api.NodeInfo
	userList []api.UserInfo
	tag      string
	plan     *nodePlan

	tasks []periodicTask

	// limiter bookkeeping; only touched by the user monitor task.
	limitedUsers map[api.UserInfo]LimitInfo
	warnedUsers  map[api.UserInfo]int

	ibm        inbound.Manager
	obm        outbound.Manager
	stm        stats.Manager
	pm         policy.Manager
	dispatcher *mydispatcher.DefaultDispatcher
	startAt    time.Time
	logger     *log.Entry
}

// New returns a Controller for one panel node.
//
// The core instance must have been created from a configuration that registers
// mydispatcher plus the inbound/outbound/stats/policy features; a missing
// feature is a wiring bug, not a user error, so it fails loudly here instead of
// panicking later on first use.
func New(server *core.Instance, apiClient api.API, config *Config, panelType string) *Controller {
	describe := apiClient.Describe()
	logger := log.WithFields(log.Fields{
		"component":  "controller",
		"panel_type": panelType,
		"panel_host": describe.APIHost,
		"node_id":    describe.NodeID,
	})

	return &Controller{
		server:     server,
		config:     config,
		apiClient:  apiClient,
		panelType:  panelType,
		ibm:        mustFeature[inbound.Manager](server, inbound.ManagerType()),
		obm:        mustFeature[outbound.Manager](server, outbound.ManagerType()),
		stm:        mustFeature[stats.Manager](server, stats.ManagerType()),
		pm:         mustFeature[policy.Manager](server, policy.ManagerType()),
		dispatcher: mustFeature[*mydispatcher.DefaultDispatcher](server, mydispatcher.Type()),
		startAt:    time.Now(),
		logger:     logger,
	}
}

// mustFeature fetches a core feature and panics with an actionable message when
// the core instance was built without it.
func mustFeature[T any](server *core.Instance, featureType any) T {
	feature := server.GetFeature(featureType)
	typed, ok := feature.(T)
	if !ok {
		panic(fmt.Sprintf("xray-core instance is missing required feature %T; XrayX core wiring is broken", featureType))
	}
	return typed
}

// Start brings the node up: fetch, describe, apply, then start the monitors.
//
// Errors are classified for the caller (see internal/errs): a panel that cannot
// be reached is retryable, while an unsupported node type or an unusable
// certificate is fatal.
func (c *Controller) Start() error {
	c.lifeMu.Lock()
	defer c.lifeMu.Unlock()

	if c.currentPlan() != nil {
		return nil // already started
	}

	nodeInfo, err := c.apiClient.GetNodeInfo()
	if err != nil {
		return errs.Retryable(fmt.Errorf("fetch node info from panel: %w", err))
	}
	if nodeInfo.Port == 0 {
		return errs.Fatal(fmt.Errorf("node %d: panel returned port 0", nodeInfo.NodeID))
	}

	tag := buildNodeTag(nodeInfo, c.config.ListenIP)
	plan, err := c.buildNodePlan(nodeInfo, tag)
	if err != nil {
		return err
	}
	if err := c.applyPlan(plan); err != nil {
		return err
	}

	userInfoPtr, err := c.apiClient.GetUserList()
	userInfo := []api.UserInfo{}
	if err != nil {
		// The node is already live; keep it that way and retry the user sync on
		// the next monitor tick instead of tearing down a working inbound.
		c.logger.Warnf("node %s applied but the user list could not be fetched yet: %v", tag, err)
	} else if userInfoPtr != nil {
		userInfo = *userInfoPtr
	}

	c.setState(nodeInfo, userInfo, tag, plan)

	if err := c.addNewUser(userInfo, nodeInfo); err != nil {
		c.logger.Errorf("add users for node %s: %v", tag, err)
	}
	if err := c.AddInboundLimiter(tag, nodeInfo.SpeedLimit, userInfo, c.config.GlobalDeviceLimitConfig); err != nil {
		c.logger.Errorf("add inbound limiter for node %s: %v", tag, err)
	}
	c.syncRules(nodeInfo)

	if c.config.AutoSpeedLimitConfig == nil {
		c.config.AutoSpeedLimitConfig = &AutoSpeedLimitConfig{}
	}
	c.limitedUsers = make(map[api.UserInfo]LimitInfo)
	c.warnedUsers = make(map[api.UserInfo]int)

	c.startTasks(nodeInfo)
	return nil
}

// startTasks registers and launches the periodic monitors.
func (c *Controller) startTasks(nodeInfo *api.NodeInfo) {
	interval := time.Duration(c.config.UpdatePeriodic) * time.Second
	c.tasks = []periodicTask{
		{tag: "node monitor", Periodic: &task.Periodic{Interval: interval, Execute: c.nodeInfoMonitor}},
		{tag: "user monitor", Periodic: &task.Periodic{Interval: interval, Execute: c.userInfoMonitor}},
	}
	if nodeInfo.EnableTLS && !c.config.EnableREALITY {
		c.tasks = append(c.tasks, periodicTask{
			tag:      "cert monitor",
			Periodic: &task.Periodic{Interval: interval * 60, Execute: c.certMonitor},
		})
	}

	for i := range c.tasks {
		c.logger.Infof("start %s task (interval %s)", c.tasks[i].tag, c.tasks[i].Periodic.Interval)
		go func(t periodicTask) {
			// A monitor that returns an error stops its own loop; report it with
			// the task name so the operator knows which loop died.
			if err := t.Start(); err != nil {
				c.logger.Errorf("%s task stopped: %v", t.tag, err)
			}
		}(c.tasks[i])
	}
}

// Close stops the monitors and removes the node handlers. It is idempotent.
func (c *Controller) Close() error {
	c.lifeMu.Lock()
	defer c.lifeMu.Unlock()

	for i := range c.tasks {
		if c.tasks[i].Periodic == nil {
			continue
		}
		if err := c.tasks[i].Periodic.Close(); err != nil {
			c.logger.Warnf("close %s task: %v", c.tasks[i].tag, err)
		}
	}
	c.tasks = nil

	c.applyMu.Lock()
	plan := c.currentPlan()
	if plan != nil {
		if err := c.removePlan(plan); err != nil {
			c.logger.Warnf("remove node %s while closing: %v", plan.tag, err)
		}
	}
	c.applyMu.Unlock()

	if plan != nil {
		if err := c.DeleteInboundLimiter(plan.tag); err != nil {
			c.logger.Debugf("delete inbound limiter for %s: %v", plan.tag, err)
		}
	}

	c.setState(nil, nil, "", nil)
	return nil
}

// currentPlan returns the applied plan, if any.
func (c *Controller) currentPlan() *nodePlan {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.plan
}

// setPlan publishes a new plan.
func (c *Controller) setPlan(plan *nodePlan) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c.plan = plan
	if plan != nil {
		c.tag = plan.tag
	}
}

// setState publishes a complete node state in one step.
func (c *Controller) setState(nodeInfo *api.NodeInfo, users []api.UserInfo, tag string, plan *nodePlan) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c.nodeInfo = nodeInfo
	c.userList = users
	c.tag = tag
	c.plan = plan
}

// snapshot returns one consistent view of the applied node state.
func (c *Controller) snapshot() (nodeInfo *api.NodeInfo, users []api.UserInfo, tag string, plan *nodePlan) {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	users = make([]api.UserInfo, len(c.userList))
	copy(users, c.userList)
	return c.nodeInfo, users, c.tag, c.plan
}

// nodeInfoMonitor re-synchronises the node description and the user list.
//
// Failure policy: any error leaves the currently applied node untouched. A node
// is only ever replaced by a fully built plan, and a failed swap is rolled back
// inside applyPlan.
func (c *Controller) nodeInfoMonitor() error {
	// Give the freshly started node one update period of quiet.
	if time.Since(c.startAt) < time.Duration(c.config.UpdatePeriodic)*time.Second {
		return nil
	}

	oldNodeInfo, oldUsers, oldTag, _ := c.snapshot()
	if oldNodeInfo == nil {
		return nil
	}

	newNodeInfo, err := c.apiClient.GetNodeInfo()
	if err != nil {
		if err.Error() != api.NodeNotModified {
			c.logger.Warnf("fetch node info: %v", err)
			return nil
		}
		newNodeInfo = oldNodeInfo
	}

	newUsersPtr, err := c.apiClient.GetUserList()
	newUsers := oldUsers
	if err != nil {
		if err.Error() != api.UserNotModified {
			c.logger.Warnf("fetch user list: %v", err)
			return nil
		}
	} else if newUsersPtr != nil {
		newUsers = *newUsersPtr
	}

	nodeChanged := !reflect.DeepEqual(oldNodeInfo, newNodeInfo)
	if !nodeChanged {
		deleted, added := compareUserList(oldUsers, newUsers)
		if len(deleted) > 0 {
			emails := make([]string, 0, len(deleted))
			for _, u := range deleted {
				emails = append(emails, buildUserTagWithTag(oldTag, &u))
			}
			if err := c.removeUsers(emails, oldTag); err != nil {
				c.logger.Warnf("remove %d user(s): %v", len(emails), err)
			}
		}
		if len(added) > 0 {
			if err := c.addNewUser(added, newNodeInfo); err != nil {
				c.logger.Warnf("add %d user(s): %v", len(added), err)
			}
			if err := c.UpdateInboundLimiter(oldTag, added); err != nil {
				c.logger.Warnf("update inbound limiter for %d user(s): %v", len(added), err)
			}
		}
		c.logger.Infof("user list synced: %d deleted, %d added", len(deleted), len(added))
		c.setState(oldNodeInfo, newUsers, oldTag, c.currentPlan())
		c.syncRules(oldNodeInfo)
		return nil
	}

	// Node changed: describe the new node completely before touching anything.
	newTag := buildNodeTag(newNodeInfo, c.config.ListenIP)
	newPlan, err := c.buildNodePlan(newNodeInfo, newTag)
	if err != nil {
		c.logger.Errorf("node %d changed but the new configuration is invalid, keeping the previous one: %v", newNodeInfo.NodeID, err)
		return nil
	}

	c.applyMu.Lock()
	err = c.applyPlan(newPlan)
	c.applyMu.Unlock()
	if err != nil {
		c.logger.Errorf("apply node %s failed, previous node %s kept: %v", newTag, oldTag, err)
		return nil
	}
	c.logger.Infof("node applied: %s -> %s (port %d, type %s)", oldTag, newTag, newNodeInfo.Port, newNodeInfo.NodeType)

	if err := c.DeleteInboundLimiter(oldTag); err != nil {
		c.logger.Debugf("delete inbound limiter for %s: %v", oldTag, err)
	}
	c.setState(newNodeInfo, newUsers, newTag, newPlan)

	if err := c.addNewUser(newUsers, newNodeInfo); err != nil {
		c.logger.Errorf("add users for node %s: %v", newTag, err)
	}
	if err := c.AddInboundLimiter(newTag, newNodeInfo.SpeedLimit, newUsers, c.config.GlobalDeviceLimitConfig); err != nil {
		c.logger.Errorf("add inbound limiter for node %s: %v", newTag, err)
	}
	c.syncRules(newNodeInfo)
	return nil
}

// syncRules pulls the detection rules of the panel and applies them.
func (c *Controller) syncRules(nodeInfo *api.NodeInfo) {
	if c.config.DisableGetRule || nodeInfo == nil {
		return
	}
	ruleList, err := c.apiClient.GetNodeRule()
	if err != nil {
		if err.Error() != api.RuleNotModified {
			c.logger.Warnf("fetch rule list: %v", err)
		}
		return
	}
	if ruleList == nil || len(*ruleList) == 0 {
		return
	}
	tag := c.tagOf()
	if err := c.UpdateRule(tag, *ruleList); err != nil {
		c.logger.Warnf("update rules for %s: %v", tag, err)
		return
	}
	c.logger.Infof("applied %d detection rule(s)", len(*ruleList))
}

// NodeTag returns the inbound tag of the currently applied node ("" before the
// first successful Start). It is a read-only accessor used by the panel runtime
// for logging and for the status endpoint.
func (c *Controller) NodeTag() string {
	return c.tagOf()
}

func (c *Controller) tagOf() string {
	_, _, tag, _ := c.snapshot()
	return tag
}

// userInfoMonitor reports status/traffic/online users and enforces the automatic
// speed limit.
func (c *Controller) userInfoMonitor() error {
	if time.Since(c.startAt) < time.Duration(c.config.UpdatePeriodic)*time.Second {
		return nil
	}
	nodeInfo, users, tag, _ := c.snapshot()
	if nodeInfo == nil {
		return nil
	}

	c.reportNodeStatus()
	c.releaseExpiredSpeedLimits(tag)

	userTraffic, upCounters, downCounters := c.collectTraffic(users)
	if len(userTraffic) > 0 {
		c.reportTraffic(userTraffic, upCounters, downCounters)
	}
	c.reportOnlineUsers(tag)
	c.reportIllegalUsers(tag)
	return nil
}

func (c *Controller) reportNodeStatus() {
	cpu, mem, disk, uptime, err := serverstatus.GetSystemInfo()
	if err != nil {
		c.logger.Warnf("read system status: %v", err)
	}
	if err := c.apiClient.ReportNodeStatus(&api.NodeStatus{CPU: cpu, Mem: mem, Disk: disk, Uptime: uptime}); err != nil {
		c.logger.Warnf("report node status: %v", err)
	}
}

// releaseExpiredSpeedLimits lifts the temporary limits that have expired.
func (c *Controller) releaseExpiredSpeedLimits(tag string) {
	if c.config.AutoSpeedLimitConfig == nil || c.config.AutoSpeedLimitConfig.Limit <= 0 || len(c.limitedUsers) == 0 {
		return
	}
	released := make([]api.UserInfo, 0, len(c.limitedUsers))
	for user, info := range c.limitedUsers {
		if time.Now().Unix() <= info.end {
			c.logger.Debugf("user %s still limited to %d until %s",
				buildUserTagWithTag(tag, &user), info.currentSpeedLimit, time.Unix(info.end, 0).Format(time.RFC3339))
			continue
		}
		user.SpeedLimit = info.originSpeedLimit
		released = append(released, user)
		delete(c.limitedUsers, user)
		c.logger.Infof("user %s speed limit released", buildUserTagWithTag(tag, &user))
	}
	if len(released) > 0 {
		if err := c.UpdateInboundLimiter(tag, released); err != nil {
			c.logger.Warnf("release speed limit for %d user(s): %v", len(released), err)
		}
	}
}

// collectTraffic reads and (later) resets the per-user counters.
func (c *Controller) collectTraffic(users []api.UserInfo) (userTraffic []api.UserTraffic, upCounters, downCounters []stats.Counter) {
	tag := c.tagOf()
	autoLimit := int64(0)
	if c.config.AutoSpeedLimitConfig != nil {
		autoLimit = int64(c.config.AutoSpeedLimitConfig.Limit)
	}
	updatePeriodic := int64(c.config.UpdatePeriodic)
	throttled := make([]api.UserInfo, 0)

	for _, user := range users {
		userTag := buildUserTagWithTag(tag, &user)
		up, down, upCounter, downCounter := c.getTraffic(userTag)
		if up == 0 && down == 0 {
			delete(c.warnedUsers, user)
			continue
		}
		c.logger.Debugf("traffic counted: tag=%s up=%d down=%d", userTag, up, down)

		if autoLimit > 0 && (down > autoLimit*1000000*updatePeriodic/8 || up > autoLimit*1000000*updatePeriodic/8) {
			if _, alreadyLimited := c.limitedUsers[user]; !alreadyLimited {
				if c.config.AutoSpeedLimitConfig.WarnTimes == 0 {
					c.limitUser(user, tag, &throttled)
				} else if c.warnedUsers[user]++; c.warnedUsers[user] > c.config.AutoSpeedLimitConfig.WarnTimes {
					c.limitUser(user, tag, &throttled)
					delete(c.warnedUsers, user)
				}
			}
		} else if c.config.AutoSpeedLimitConfig != nil && autoLimit > 0 {
			delete(c.warnedUsers, user)
		}

		userTraffic = append(userTraffic, api.UserTraffic{UID: user.UID, Email: user.Email, Upload: up, Download: down})
		if upCounter != nil {
			upCounters = append(upCounters, upCounter)
		}
		if downCounter != nil {
			downCounters = append(downCounters, downCounter)
		}
	}

	if len(throttled) > 0 {
		if err := c.UpdateInboundLimiter(tag, throttled); err != nil {
			c.logger.Warnf("apply temporary speed limit: %v", err)
		}
	}
	return userTraffic, upCounters, downCounters
}

// limitUser applies the configured temporary speed limit to one user.
func (c *Controller) limitUser(user api.UserInfo, tag string, throttled *[]api.UserInfo) {
	conf := c.config.AutoSpeedLimitConfig
	c.limitedUsers[user] = LimitInfo{
		end:               time.Now().Unix() + int64(conf.LimitDuration*60),
		currentSpeedLimit: conf.LimitSpeed,
		originSpeedLimit:  user.SpeedLimit,
	}
	c.logger.Infof("user %s limited to %d Mbps until %s",
		buildUserTagWithTag(tag, &user), conf.LimitSpeed, time.Unix(c.limitedUsers[user].end, 0).Format(time.RFC3339))
	user.SpeedLimit = uint64((conf.LimitSpeed * 1000000) / 8)
	*throttled = append(*throttled, user)
}

// reportTraffic uploads the collected traffic and only resets the counters once
// the panel accepted the report, so a failed report never loses traffic.
func (c *Controller) reportTraffic(userTraffic []api.UserTraffic, upCounters, downCounters []stats.Counter) {
	c.logger.Infof("reporting traffic for %d user(s), first: uid=%d up=%d down=%d",
		len(userTraffic), userTraffic[0].UID, userTraffic[0].Upload, userTraffic[0].Download)

	if c.config.DisableUploadTraffic {
		// Traffic reporting is disabled on purpose: the counters must still be
		// reset, otherwise they grow unbounded for the lifetime of the process.
		c.resetTraffic(upCounters, downCounters)
		return
	}
	if err := c.apiClient.ReportUserTraffic(&userTraffic); err != nil {
		c.logger.Warnf("report traffic for %d user(s): %v (counters kept for the next round)", len(userTraffic), err)
		return
	}
	c.resetTraffic(upCounters, downCounters)
}

func (c *Controller) reportOnlineUsers(tag string) {
	online, err := c.GetOnlineDevice(tag)
	if err != nil {
		c.logger.Warnf("read online devices: %v", err)
		return
	}
	if online == nil || len(*online) == 0 {
		return
	}
	if err := c.apiClient.ReportNodeOnlineUsers(online); err != nil {
		c.logger.Warnf("report %d online user(s): %v", len(*online), err)
		return
	}
	c.logger.Infof("reported %d online user(s)", len(*online))
}

func (c *Controller) reportIllegalUsers(tag string) {
	detected, err := c.GetDetectResult(tag)
	if err != nil {
		c.logger.Warnf("read detection results: %v", err)
		return
	}
	if detected == nil || len(*detected) == 0 {
		return
	}
	if err := c.apiClient.ReportIllegal(detected); err != nil {
		c.logger.Warnf("report %d illegal behaviour(s): %v", len(*detected), err)
		return
	}
	c.logger.Infof("reported %d illegal behaviour(s)", len(*detected))
}

// buildNodeTag renders the inbound/outbound tag of a node.
func buildNodeTag(nodeInfo *api.NodeInfo, listenIP string) string {
	return fmt.Sprintf("%s_%s_%d", nodeInfo.NodeType, listenIP, nodeInfo.Port)
}

// certMonitor renews the TLS certificate of the node.
func (c *Controller) certMonitor() error {
	nodeInfo, _, _, _ := c.snapshot()
	if nodeInfo == nil || !nodeInfo.EnableTLS || c.config.EnableREALITY {
		return nil
	}
	if c.config.CertConfig == nil {
		c.logger.Error("node has TLS enabled but ControllerConfig.CertConfig is missing; certificate renewal is skipped")
		return nil
	}
	switch c.config.CertConfig.CertMode {
	case "dns", "http", "tls":
		acme, err := mylego.New(c.config.CertConfig)
		if err != nil {
			c.logger.Errorf("create ACME client: %v", err)
			return nil
		}
		if _, _, _, err := acme.RenewCert(); err != nil {
			c.logger.Warnf("renew certificate for %s: %v", c.config.CertConfig.CertDomain, err)
		}
	}
	return nil
}
