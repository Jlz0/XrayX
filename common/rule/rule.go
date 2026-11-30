// Package rule is to control the audit rule behaviors
package rule

import (
	"context"
	"sync"

	mapset "github.com/deckarep/golang-set"
	xerrors "github.com/xtls/xray-core/common/errors"

	"github.com/Jlz0/XrayX/api"
	"github.com/Jlz0/XrayX/common/limiter"
)

// Manager holds the audit rules and the detected behaviors of every inbound.
type Manager struct {
	InboundRule         *sync.Map // Key: Tag, Value: []api.DetectRule
	InboundDetectResult *sync.Map // key: Tag, Value: mapset.Set []api.DetectResult

	// mu serialises the read-modify-write sequences on InboundDetectResult so
	// that a report cannot drop results written concurrently by connections.
	mu sync.Mutex
}

// New returns an empty rule manager.
func New() *Manager {
	return &Manager{
		InboundRule:         new(sync.Map),
		InboundDetectResult: new(sync.Map),
	}
}

// UpdateRule stores the rule list of an inbound.
//
// Rules arrive already compiled from the panel client, so a nil Pattern means
// the panel produced a broken rule. Such entries are dropped here instead of
// panicking later in Detect.
func (r *Manager) UpdateRule(tag string, newRuleList []api.DetectRule) error {
	filtered := make([]api.DetectRule, 0, len(newRuleList))
	var invalid int
	for _, detectRule := range newRuleList {
		if detectRule.Pattern == nil {
			invalid++
			continue
		}
		filtered = append(filtered, detectRule)
	}
	if invalid > 0 {
		xerrors.LogWarning(context.Background(), "rule: skip ", invalid, " rule(s) without compiled pattern, tag=", tag)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if value, ok := r.InboundRule.Load(tag); ok {
		if oldRuleList, ok := value.([]api.DetectRule); ok && sameRuleList(oldRuleList, filtered) {
			return nil
		}
	}
	r.InboundRule.Store(tag, filtered)
	return nil
}

// sameRuleList reports whether both lists describe the same rules. Comparing
// the compiled patterns by pointer avoids reflect.DeepEqual, which would walk
// the whole regexp machine (including its mutex).
func sameRuleList(a, b []api.DetectRule) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Pattern != b[i].Pattern {
			return false
		}
	}
	return true
}

// GetDetectResult returns and clears the detected behaviors of an inbound.
func (r *Manager) GetDetectResult(tag string) (*[]api.DetectResult, error) {
	detectResult := make([]api.DetectResult, 0)

	r.mu.Lock()
	defer r.mu.Unlock()

	value, ok := r.InboundDetectResult.LoadAndDelete(tag)
	if !ok {
		return &detectResult, nil
	}
	resultSet, ok := value.(mapset.Set)
	if !ok || resultSet == nil {
		return &detectResult, nil
	}
	it := resultSet.Iterator()
	for result := range it.C {
		if detectResultItem, ok := result.(api.DetectResult); ok {
			detectResult = append(detectResult, detectResultItem)
		}
	}
	return &detectResult, nil
}

// Detect reports whether destination hits a rule of the inbound and records the
// hit for the user encoded in email (the unified user key tag|email|uid).
func (r *Manager) Detect(tag string, destination string, email string) (reject bool) {
	value, ok := r.InboundRule.Load(tag)
	if !ok {
		return false
	}
	ruleList, ok := value.([]api.DetectRule)
	if !ok {
		return false
	}

	hitRuleID := -1
	for _, detectRule := range ruleList {
		if detectRule.Pattern == nil {
			continue
		}
		if detectRule.Pattern.MatchString(destination) {
			hitRuleID = detectRule.ID
			reject = true
			break
		}
	}
	if !reject || hitRuleID == -1 {
		return false
	}

	uid, err := limiter.ParseUserKeyUID(email)
	if err != nil {
		xerrors.LogDebug(context.Background(), "rule: cannot resolve uid, tag=", tag, " err=", err)
		return true
	}

	hit := api.DetectResult{UID: uid, RuleID: hitRuleID}

	r.mu.Lock()
	defer r.mu.Unlock()

	newSet := mapset.NewSetWith(hit)
	if value, loaded := r.InboundDetectResult.LoadOrStore(tag, newSet); loaded {
		resultSet, ok := value.(mapset.Set)
		if !ok || resultSet == nil {
			return true
		}
		// Only write back when the record is new.
		if resultSet.Add(hit) {
			r.InboundDetectResult.Store(tag, resultSet)
		}
	}
	return true
}
