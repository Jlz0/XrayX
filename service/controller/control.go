package controller

import (
	"context"
	"fmt"

	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/inbound"
	"github.com/xtls/xray-core/features/outbound"
	"github.com/xtls/xray-core/features/stats"
	"github.com/xtls/xray-core/proxy"
	"github.com/xtls/xray-core/transport"

	"github.com/Jlz0/XrayX/api"
	"github.com/Jlz0/XrayX/common/limiter"
)

// statsOutboundWrapper disables splice copy on the outbound path so that Vision
// and REALITY connections keep flowing through the userland statistics writer.
// Without it the kernel fast path bypasses the per-user counters and the panel
// silently under-reports traffic.
type statsOutboundWrapper struct {
	outbound.Handler
}

func (w *statsOutboundWrapper) Dispatch(ctx context.Context, link *transport.Link) {
	if sess := session.InboundFromContext(ctx); sess != nil {
		sess.CanSpliceCopy = 3
	}
	w.Handler.Dispatch(ctx, link)
}

func (c *Controller) addInbound(config *core.InboundHandlerConfig) error {
	rawHandler, err := core.CreateObject(c.server, config)
	if err != nil {
		return err
	}
	handler, ok := rawHandler.(inbound.Handler)
	if !ok {
		return fmt.Errorf("object built from inbound config %s is not an inbound.Handler", config.Tag)
	}
	return c.ibm.AddHandler(context.Background(), handler)
}

func (c *Controller) addOutbound(config *core.OutboundHandlerConfig) error {
	rawHandler, err := core.CreateObject(c.server, config)
	if err != nil {
		return err
	}
	handler, ok := rawHandler.(outbound.Handler)
	if !ok {
		return fmt.Errorf("object built from outbound config %s is not an outbound.Handler", config.Tag)
	}
	return c.obm.AddHandler(context.Background(), &statsOutboundWrapper{Handler: handler})
}

func (c *Controller) addUsers(users []*protocol.User, tag string) error {
	userManager, err := c.userManager(tag)
	if err != nil {
		return err
	}
	added := 0
	for _, item := range users {
		if item == nil {
			continue
		}
		memoryUser, err := item.ToMemoryUser()
		if err != nil {
			return fmt.Errorf("convert user %s: %w", item.Email, err)
		}
		if err := userManager.AddUser(context.Background(), memoryUser); err != nil {
			return fmt.Errorf("add user %s to %s: %w", item.Email, tag, err)
		}
		// Pre-register the per-user counters: Xray-core only increments counters
		// that already exist when the connection is dispatched.
		if err := registerUserCounters(c.stm, memoryUser.Email); err != nil {
			c.logger.Warnf("traffic of user %s will not be counted: %v", memoryUser.Email, err)
		}
		added++
	}
	c.logger.Debugf("added %d user(s) to %s", added, tag)
	return nil
}

// registerUserCounters makes sure both traffic counters of a user exist.
func registerUserCounters(stm stats.Manager, email string) error {
	if stm == nil {
		return nil
	}
	for _, direction := range []string{"uplink", "downlink"} {
		name := "user>>>" + email + ">>>traffic>>>" + direction
		if _, err := stm.GetOrRegisterCounter(name); err != nil {
			return fmt.Errorf("register counter %s: %w", name, err)
		}
	}
	return nil
}

// unregisterUserCounters releases the counters of a removed user, so a long
// running node does not accumulate a counter for every user that ever existed.
func unregisterUserCounters(stm stats.Manager, email string) error {
	if stm == nil {
		return nil
	}
	for _, direction := range []string{"uplink", "downlink"} {
		name := "user>>>" + email + ">>>traffic>>>" + direction
		if err := stm.UnregisterCounter(name); err != nil {
			return fmt.Errorf("unregister counter %s: %w", name, err)
		}
	}
	return nil
}

func (c *Controller) removeUsers(users []string, tag string) error {
	userManager, err := c.userManager(tag)
	if err != nil {
		return err
	}
	for _, email := range users {
		if err := userManager.RemoveUser(context.Background(), email); err != nil {
			return fmt.Errorf("remove user %s from %s: %w", email, tag, err)
		}
		if err := unregisterUserCounters(c.stm, email); err != nil {
			c.logger.Debugf("release counters of %s: %v", email, err)
		}
	}
	return nil
}

// userManager resolves the proxy.UserManager of an inbound handler.
func (c *Controller) userManager(tag string) (proxy.UserManager, error) {
	handler, err := c.ibm.GetHandler(context.Background(), tag)
	if err != nil {
		return nil, fmt.Errorf("no inbound handler with tag %q: %w", tag, err)
	}
	inboundInstance, ok := handler.(proxy.GetInbound)
	if !ok {
		return nil, fmt.Errorf("inbound handler %q does not implement proxy.GetInbound", tag)
	}
	userManager, ok := inboundInstance.GetInbound().(proxy.UserManager)
	if !ok {
		return nil, fmt.Errorf("inbound handler %q does not implement proxy.UserManager", tag)
	}
	return userManager, nil
}

func (c *Controller) getTraffic(email string) (up int64, down int64, upCounter stats.Counter, downCounter stats.Counter) {
	upName := "user>>>" + email + ">>>traffic>>>uplink"
	downName := "user>>>" + email + ">>>traffic>>>downlink"
	if counter := c.stm.GetCounter(upName); counter != nil {
		if value := counter.Value(); value != 0 {
			up, upCounter = value, counter
		}
	}
	if counter := c.stm.GetCounter(downName); counter != nil {
		if value := counter.Value(); value != 0 {
			down, downCounter = value, counter
		}
	}
	return up, down, upCounter, downCounter
}

func (c *Controller) resetTraffic(upCounters, downCounters []stats.Counter) {
	for _, counter := range upCounters {
		counter.Set(0)
	}
	for _, counter := range downCounters {
		counter.Set(0)
	}
}

// AddInboundLimiter registers the rate limiter and device limiter of a node.
func (c *Controller) AddInboundLimiter(tag string, nodeSpeedLimit uint64, userList []api.UserInfo, globalDeviceLimitConfig *limiter.GlobalDeviceLimitConfig) error {
	return c.dispatcher.Limiter.AddInboundLimiter(tag, nodeSpeedLimit, &userList, globalDeviceLimitConfig)
}

// UpdateInboundLimiter refreshes the per-user limits of a node.
func (c *Controller) UpdateInboundLimiter(tag string, updatedUserList []api.UserInfo) error {
	return c.dispatcher.Limiter.UpdateInboundLimiter(tag, &updatedUserList)
}

// DeleteInboundLimiter drops the limiter state of a removed node.
func (c *Controller) DeleteInboundLimiter(tag string) error {
	return c.dispatcher.Limiter.DeleteInboundLimiter(tag)
}

func (c *Controller) GetOnlineDevice(tag string) (*[]api.OnlineUser, error) {
	return c.dispatcher.Limiter.GetOnlineDevice(tag)
}

func (c *Controller) UpdateRule(tag string, newRuleList []api.DetectRule) error {
	return c.dispatcher.RuleManager.UpdateRule(tag, newRuleList)
}

func (c *Controller) GetDetectResult(tag string) (*[]api.DetectResult, error) {
	return c.dispatcher.RuleManager.GetDetectResult(tag)
}
