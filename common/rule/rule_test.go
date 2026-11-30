package rule

import (
	"regexp"
	"testing"

	"github.com/Jlz0/XrayX/api"
	"github.com/Jlz0/XrayX/common/limiter"
)

func TestUpdateRuleDropsNilPattern(t *testing.T) {
	m := New()
	pattern := regexp.MustCompile(`^www\.example\.com$`)

	if err := m.UpdateRule("tag", []api.DetectRule{
		{ID: 1, Pattern: nil},
		{ID: 2, Pattern: pattern},
	}); err != nil {
		t.Fatal(err)
	}

	userKey := limiter.BuildUserKey("tag", "u", 5)
	if !m.Detect("tag", "www.example.com", userKey) {
		t.Fatal("destination should be rejected")
	}
	if m.Detect("tag", "other.example.com", userKey) {
		t.Fatal("destination should not be rejected")
	}

	result, err := m.GetDetectResult("tag")
	if err != nil {
		t.Fatal(err)
	}
	if len(*result) != 1 {
		t.Fatalf("got %d results, want 1", len(*result))
	}
	if (*result)[0].UID != 5 || (*result)[0].RuleID != 2 {
		t.Fatalf("unexpected result: %+v", (*result)[0])
	}

	// The report drains the results.
	result, err = m.GetDetectResult("tag")
	if err != nil {
		t.Fatal(err)
	}
	if len(*result) != 0 {
		t.Fatalf("got %d results after drain, want 0", len(*result))
	}
}

func TestDetectWithoutRuleDoesNotPanic(t *testing.T) {
	m := New()
	if err := m.UpdateRule("tag", nil); err != nil {
		t.Fatal(err)
	}
	if m.Detect("tag", "example.com", "broken-user-key") {
		t.Fatal("no rule configured, nothing can be rejected")
	}
	if result, err := m.GetDetectResult("unknown"); err != nil || len(*result) != 0 {
		t.Fatalf("unexpected result err=%v len=%d", err, len(*result))
	}
}

func TestUpdateRuleSkipsUnchangedList(t *testing.T) {
	m := New()
	pattern := regexp.MustCompile(`blocked`)
	rules := []api.DetectRule{{ID: 3, Pattern: pattern}}
	if err := m.UpdateRule("tag", rules); err != nil {
		t.Fatal(err)
	}
	if err := m.UpdateRule("tag", rules); err != nil {
		t.Fatal(err)
	}
	if value, ok := m.InboundRule.Load("tag"); !ok {
		t.Fatal("rule list missing")
	} else if stored, ok := value.([]api.DetectRule); !ok || len(stored) != 1 || stored[0].Pattern != pattern {
		t.Fatal("rule list was replaced unexpectedly")
	}
}
