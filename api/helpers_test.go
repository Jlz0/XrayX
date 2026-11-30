package api_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Jlz0/XrayX/api"
)

// TestEffectiveSpeedLimitKeepsLegacyArithmetic pins the conversion used by every
// adapter before the helper existed.
func TestEffectiveSpeedLimitKeepsLegacyArithmetic(t *testing.T) {
	for _, global := range []float64{0, 1, 1.1, 100, 0.37} {
		for _, panel := range []float64{0, 1, 10.5, 100} {
			want := uint64((panel * 1000000) / 8)
			if global > 0 {
				want = uint64((global * 1000000) / 8)
			}
			if got := api.EffectiveSpeedLimit(global, panel); got != want {
				t.Fatalf("EffectiveSpeedLimit(%v, %v) = %d, want %d", global, panel, got, want)
			}
		}
	}

	if got, want := api.EffectiveSpeedLimitUint(0, 7), uint64(7*1000000/8); got != want {
		t.Fatalf("EffectiveSpeedLimitUint(0, 7) = %d, want %d", got, want)
	}
	if got, want := api.EffectiveSpeedLimitUint(2, 7), uint64((2*1000000)/8); got != want {
		t.Fatalf("EffectiveSpeedLimitUint(2, 7) = %d, want %d", got, want)
	}
}

// TestLoadLocalRuleListSkipsBlankAndInvalidLines covers the crash and the
// block-everything rule of the previous per adapter implementation: blank lines
// compiled to an empty pattern that matches every domain, invalid patterns went
// through regexp.MustCompile and killed the process, and an unreadable path
// dereferenced a nil file handle.
func TestLoadLocalRuleListSkipsBlankAndInvalidLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rules.list")
	content := "example\\.com\n\n   \n(\nbad\\.net\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write rule list: %v", err)
	}

	ruleList := api.LoadLocalRuleList(path)
	if len(ruleList) != 2 {
		t.Fatalf("got %d rules, want 2: %+v", len(ruleList), ruleList)
	}
	if !ruleList[0].Pattern.MatchString("example.com") {
		t.Fatalf("first rule does not match: %s", ruleList[0].Pattern)
	}
	if ruleList[0].Pattern.MatchString("anything-else") {
		t.Fatal("empty pattern leaked into the rule list (it would block every domain)")
	}
	for _, rule := range ruleList {
		if rule.ID != -1 {
			t.Fatalf("local rule id = %d, want -1", rule.ID)
		}
	}

	// A missing file must not panic (the sspanel/newV2board copies deferred a
	// nil *os.File close).
	if ruleList := api.LoadLocalRuleList(filepath.Join(dir, "does-not-exist")); len(ruleList) != 0 {
		t.Fatalf("missing rule file produced %d rules", len(ruleList))
	}
	if ruleList := api.LoadLocalRuleList(""); len(ruleList) != 0 {
		t.Fatalf("empty rule path produced %d rules", len(ruleList))
	}
}

// TestAppendDetectRuleSkipsInvalidPattern replaces regexp.MustCompile on panel
// supplied patterns.
func TestAppendDetectRuleSkipsInvalidPattern(t *testing.T) {
	ruleList := make([]api.DetectRule, 0)
	ruleList = api.AppendDetectRule(ruleList, 1, "valid\\.net")
	ruleList = api.AppendDetectRule(ruleList, 2, "(")
	if len(ruleList) != 1 {
		t.Fatalf("got %d rules, want 1", len(ruleList))
	}
	if ruleList[0].ID != 1 {
		t.Fatalf("rule id = %d, want 1", ruleList[0].ID)
	}
}

// TestRedactSecrets keeps credentials and user identifiers out of logs.
func TestRedactSecrets(t *testing.T) {
	const uuid = "3f2504e0-4f89-11d3-9a0c-0305e82c3301"
	cases := []struct {
		name    string
		input   string
		forbid  []string
		require []string
	}{
		{
			name:    "query params",
			input:   "http://panel/mod_mu/users?key=supersecretkey&muKey=supersecretkey&node_id=3",
			forbid:  []string{"supersecretkey"},
			require: []string{"node_id=3", "key=su"},
		},
		{
			name:    "json member",
			input:   `{"uuid":"` + uuid + `","password":"userpassword"}`,
			forbid:  []string{uuid, "userpassword"},
			require: []string{`"uuid":"3f`},
		},
		{
			name:    "bare uuid",
			input:   "reporting user " + uuid,
			forbid:  []string{uuid},
			require: []string{"reporting user "},
		},
	}

	for _, tc := range cases {
		got := api.RedactSecrets(tc.input)
		for _, secret := range tc.forbid {
			if strings.Contains(got, secret) {
				t.Fatalf("%s: %q still contains %q", tc.name, got, secret)
			}
		}
		for _, fragment := range tc.require {
			if !strings.Contains(got, fragment) {
				t.Fatalf("%s: %q lost %q", tc.name, got, fragment)
			}
		}
	}
}

// TestSanitizeBodyTruncates guards against dumping whole panel responses.
func TestSanitizeBodyTruncates(t *testing.T) {
	body := []byte(strings.Repeat("a", 2000))
	got := api.SanitizeBody(body)
	if len(got) > 400 {
		t.Fatalf("sanitized body is %d bytes long", len(got))
	}
	if !strings.HasSuffix(got, "...(truncated)") {
		t.Fatalf("sanitized body was not marked as truncated: %q", got)
	}
}

// TestMaskSecret documents the masking shape used in logs.
func TestMaskSecret(t *testing.T) {
	if got := api.MaskSecret("short"); got != "*****" {
		t.Fatalf("MaskSecret(short) = %q", got)
	}
	if got := api.MaskSecret("0123456789abcdef"); got == "0123456789abcdef" || !strings.HasPrefix(got, "01") {
		t.Fatalf("MaskSecret(long) = %q", got)
	}
	if got := api.MaskSecret(""); got != "" {
		t.Fatalf("MaskSecret(empty) = %q", got)
	}
}

// TestRedactErrorKeepsErrorChain pins that redacting a transport error still
// leaves errors.Is/errors.As working for the caller.
func TestRedactErrorKeepsErrorChain(t *testing.T) {
	original := fmt.Errorf("Get %q: %w", "http://panel/mod_mu/users?key=supersecret", context.DeadlineExceeded)

	redacted := api.RedactError(original)
	if strings.Contains(redacted.Error(), "supersecret") {
		t.Fatalf("redacted error still contains the key: %s", redacted.Error())
	}
	if !errors.Is(redacted, context.DeadlineExceeded) {
		t.Fatalf("redacted error lost the wrapped cause: %v", redacted)
	}

	// an error without secrets is returned unchanged
	plain := errors.New("boom")
	if got := api.RedactError(plain); got != plain {
		t.Fatalf("RedactError(plain) = %v, want the original error", got)
	}
	if got := api.RedactError(nil); got != nil {
		t.Fatalf("RedactError(nil) = %v", got)
	}
}
