package controller

import (
	"context"
	"fmt"

	"github.com/xtls/xray-core/core"

	"github.com/Jlz0/XrayX/api"
	"github.com/Jlz0/XrayX/internal/errs"
)

// nodePlan is the complete, immutable set of Xray-core handlers that represent
// one node: everything that has to be added or removed as a unit.
//
// Splitting "describe the node" (buildPlan, side-effect free) from "make it live"
// (applyPlan) is what makes the apply invariant possible: every error that can be
// detected without touching the running instance — bad REALITY key, missing
// certificate, malformed panel payload — is detected while the old node is still
// serving traffic.
type nodePlan struct {
	tag          string
	inbounds     []*core.InboundHandlerConfig
	outbounds    []*core.OutboundHandlerConfig
	inboundTags  []string
	outboundTags []string
}

// buildNodePlan renders the handlers for nodeInfo without touching core state.
func (c *Controller) buildNodePlan(nodeInfo *api.NodeInfo, tag string) (*nodePlan, error) {
	plan := &nodePlan{tag: tag}

	if nodeInfo.NodeType != "Shadowsocks-Plugin" {
		inboundConfig, err := InboundBuilder(c.config, nodeInfo, tag)
		if err != nil {
			return nil, errs.Fatal(fmt.Errorf("build inbound for node %s: %w", tag, err))
		}
		outboundConfig, err := OutboundBuilder(c.config, nodeInfo, tag)
		if err != nil {
			return nil, errs.Fatal(fmt.Errorf("build outbound for node %s: %w", tag, err))
		}
		plan.addInbound(tag, inboundConfig)
		plan.addOutbound(tag, outboundConfig)
		return plan, nil
	}

	// Shadowsocks-Plugin needs a plain Shadowsocks inbound for the SS layer and a
	// second inbound (on port+1) for the streaming transport in front of it.
	lowerNode := *nodeInfo
	lowerNode.TransportProtocol = "tcp"
	lowerNode.EnableTLS = false

	inboundConfig, err := InboundBuilder(c.config, &lowerNode, tag)
	if err != nil {
		return nil, errs.Fatal(fmt.Errorf("build shadowsocks inbound for node %s: %w", tag, err))
	}
	outboundConfig, err := OutboundBuilder(c.config, &lowerNode, tag)
	if err != nil {
		return nil, errs.Fatal(fmt.Errorf("build shadowsocks outbound for node %s: %w", tag, err))
	}
	plan.addInbound(tag, inboundConfig)
	plan.addOutbound(tag, outboundConfig)

	frontNode := *nodeInfo
	frontNode.Port++
	frontNode.NodeType = "dokodemo-door"
	frontTag := fmt.Sprintf("dokodemo-door_%s+1", tag)

	frontInbound, err := InboundBuilder(c.config, &frontNode, frontTag)
	if err != nil {
		return nil, errs.Fatal(fmt.Errorf("build front inbound for node %s: %w", frontTag, err))
	}
	frontOutbound, err := OutboundBuilder(c.config, &frontNode, frontTag)
	if err != nil {
		return nil, errs.Fatal(fmt.Errorf("build front outbound for node %s: %w", frontTag, err))
	}
	plan.addInbound(frontTag, frontInbound)
	plan.addOutbound(frontTag, frontOutbound)

	return plan, nil
}

func (p *nodePlan) addInbound(tag string, cfg *core.InboundHandlerConfig) {
	p.inbounds = append(p.inbounds, cfg)
	p.inboundTags = append(p.inboundTags, tag)
}

func (p *nodePlan) addOutbound(tag string, cfg *core.OutboundHandlerConfig) {
	p.outbounds = append(p.outbounds, cfg)
	p.outboundTags = append(p.outboundTags, tag)
}

// applyPlan swaps the live node for plan.
//
// The handlers of the currently applied plan are removed first because the new
// plan usually reuses the same listen port; the new handlers are then added. If
// any add fails, everything that was added is removed again and the previous
// plan is re-applied, so a failed apply leaves the node exactly as it was.
func (c *Controller) applyPlan(plan *nodePlan) error {
	previous := c.currentPlan()

	if previous != nil {
		if err := c.removePlan(previous); err != nil {
			return errs.Retryable(fmt.Errorf("remove previous node %s: %w", previous.tag, err))
		}
	}

	if err := c.addPlan(plan); err != nil {
		if previous == nil {
			return err
		}
		c.logger.Errorf("applying node %s failed (%v), rolling back to %s", plan.tag, err, previous.tag)
		if rollbackErr := c.addPlan(previous); rollbackErr != nil {
			return errs.Fatal(fmt.Errorf("apply node %s failed (%v) and rollback failed (%w)", plan.tag, err, rollbackErr))
		}
		c.setPlan(previous)
		return err
	}

	c.setPlan(plan)
	return nil
}

// addPlan registers every handler of plan, removing partial progress on failure.
func (c *Controller) addPlan(plan *nodePlan) error {
	if plan == nil {
		return nil
	}
	addedInbounds := 0
	for i, cfg := range plan.inbounds {
		if err := c.addInbound(cfg); err != nil {
			c.removeInbounds(plan.inboundTags[:addedInbounds])
			return errs.Retryable(fmt.Errorf("add inbound %s: %w", plan.inboundTags[i], err))
		}
		addedInbounds++
	}
	addedOutbounds := 0
	for i, cfg := range plan.outbounds {
		if err := c.addOutbound(cfg); err != nil {
			c.removeOutbounds(plan.outboundTags[:addedOutbounds])
			c.removeInbounds(plan.inboundTags)
			return errs.Retryable(fmt.Errorf("add outbound %s: %w", plan.outboundTags[i], err))
		}
		addedOutbounds++
	}
	return nil
}

// removePlan unregisters every handler of plan.
func (c *Controller) removePlan(plan *nodePlan) error {
	if plan == nil {
		return nil
	}
	var firstErr error
	if err := c.removeOutbounds(plan.outboundTags); err != nil {
		firstErr = err
	}
	if err := c.removeInbounds(plan.inboundTags); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

func (c *Controller) removeInbounds(tags []string) error {
	var firstErr error
	for _, tag := range tags {
		if err := c.ibm.RemoveHandler(context.Background(), tag); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (c *Controller) removeOutbounds(tags []string) error {
	var firstErr error
	for _, tag := range tags {
		if err := c.obm.RemoveHandler(context.Background(), tag); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
