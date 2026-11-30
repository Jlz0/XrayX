package panel

import (
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/Jlz0/XrayX/internal/observability"
	"github.com/Jlz0/XrayX/internal/version"
)

// statusSecretPattern masks credential-shaped query parameters before an error
// string is published on the status endpoint. The API layer already redacts its
// own requests, but a generic scrub here keeps the status document safe even if
// an adapter forwards an unredacted message.
var statusSecretPattern = regexp.MustCompile(`(?i)(key|apikey|token|mukey|password|secret)=([^&\s"']+)`)

// maxStatusErrorLen bounds the error text stored in the status document.
const maxStatusErrorLen = 300

// sanitizeStatusError renders an error for the status document: credentials are
// masked and the text is truncated so a chatty adapter cannot bloat the payload.
func sanitizeStatusError(err error) string {
	if err == nil {
		return ""
	}
	message := statusSecretPattern.ReplaceAllString(err.Error(), "$1=***")
	if len(message) > maxStatusErrorLen {
		message = message[:maxStatusErrorLen] + "…"
	}
	return message
}

// Node runtime states reported by the status endpoint.
const (
	nodeStateRunning = "running"
	nodeStatePending = "pending"
	nodeStateFailed  = "failed"
)

// nodeState is the observable view of one configured node.
type nodeState struct {
	panelType string
	panelHost string
	nodeID    int
	tag       string
	state     string
	attempts  int
	lastError string
}

// statusState groups the fields the status endpoint reads.
//
// It has its own mutex on purpose: the status endpoint runs on an HTTP goroutine
// and must never block on (or be blocked by) the lifecycle lock that Close and
// Apply hold while shutting the runtime down. Callers holding p.access and the
// HTTP handlers only ever contend on this mutex for microseconds.
type statusState struct {
	mu        sync.RWMutex
	startedAt time.Time
	running   bool
	nodes     map[int]*nodeState
}

// Status renders the current runtime state for the observability endpoint.
func (p *Panel) Status() observability.Snapshot {
	p.status.mu.RLock()
	defer p.status.mu.RUnlock()

	snapshot := observability.Snapshot{
		Version:   version.Version,
		XrayCore:  version.XrayCoreVersion(),
		StartedAt: p.status.startedAt,
		Running:   p.status.running,
		Nodes:     make([]observability.Node, 0, len(p.status.nodes)),
	}
	if !p.status.startedAt.IsZero() {
		snapshot.UptimeSeconds = int64(time.Since(p.status.startedAt).Seconds())
	}

	indexes := make([]int, 0, len(p.status.nodes))
	for index := range p.status.nodes {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	for _, index := range indexes {
		node := p.status.nodes[index]
		if node == nil {
			continue
		}
		snapshot.Nodes = append(snapshot.Nodes, observability.Node{
			PanelType: node.panelType,
			PanelHost: node.panelHost,
			NodeID:    node.nodeID,
			Tag:       node.tag,
			State:     node.state,
			Attempts:  node.attempts,
			LastError: node.lastError,
		})
	}
	return snapshot
}

// resetStatus prepares the observable state for a new runtime.
func (p *Panel) resetStatus(nodeCount int) {
	p.status.mu.Lock()
	defer p.status.mu.Unlock()
	p.status.startedAt = time.Now()
	p.status.running = false
	p.status.nodes = make(map[int]*nodeState, nodeCount)
}

// updateNode mutates the observable state of one node.
func (p *Panel) updateNode(index int, mutate func(node *nodeState)) {
	p.status.mu.Lock()
	defer p.status.mu.Unlock()
	if p.status.nodes == nil {
		p.status.nodes = make(map[int]*nodeState)
	}
	node := p.status.nodes[index]
	if node == nil {
		node = &nodeState{}
		p.status.nodes[index] = node
	}
	mutate(node)
}

// setNodeIdentity records the static identity of a node.
func (p *Panel) setNodeIdentity(index int, panelType, panelHost string, nodeID int, tag string) {
	p.updateNode(index, func(node *nodeState) {
		node.panelType = panelType
		node.panelHost = panelHost
		node.nodeID = nodeID
		node.tag = tag
		node.state = nodeStatePending
	})
}

// setNodeRunning marks a node as applied.
func (p *Panel) setNodeRunning(index int, tag string) {
	p.updateNode(index, func(node *nodeState) {
		node.tag = tag
		node.state = nodeStateRunning
		node.lastError = ""
	})
}

// setNodePending marks a node as waiting for its panel.
func (p *Panel) setNodePending(index int, err error) {
	p.updateNode(index, func(node *nodeState) {
		node.state = nodeStatePending
		node.attempts++
		node.lastError = sanitizeStatusError(err)
	})
}

// setNodeFailed marks a node as permanently failed.
func (p *Panel) setNodeFailed(index int, err error) {
	p.updateNode(index, func(node *nodeState) {
		node.state = nodeStateFailed
		node.lastError = sanitizeStatusError(err)
	})
}

// setRuntimeRunning publishes the process-level running flag.
func (p *Panel) setRuntimeRunning(running bool) {
	p.status.mu.Lock()
	defer p.status.mu.Unlock()
	p.status.running = running
	if !running {
		p.status.startedAt = time.Time{}
	}
}
