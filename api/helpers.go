package api

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strings"

	log "github.com/sirupsen/logrus"
)

// EffectiveSpeedLimit converts the effective node speed limit from MBps to Bps.
//
// The global configuration wins when it is set, otherwise the value published
// by the panel is used. The float arithmetic is kept byte for byte identical to
// the expression the adapters used to inline.
func EffectiveSpeedLimit(globalLimit, panelLimit float64) uint64 {
	if globalLimit > 0 {
		return uint64((globalLimit * 1000000) / 8)
	}
	return uint64((panelLimit * 1000000) / 8)
}

// EffectiveSpeedLimitUint is EffectiveSpeedLimit for panels that publish an
// integer speed limit (proxypanel).
func EffectiveSpeedLimitUint(globalLimit float64, panelLimit uint64) uint64 {
	if globalLimit > 0 {
		return uint64((globalLimit * 1000000) / 8)
	}
	return panelLimit * 1000000 / 8
}

// NewDetectRule compiles a regular expression supplied by a panel.
//
// Panels are external input: a single malformed pattern used to take the whole
// node down through regexp.MustCompile. Callers get an error and can keep the
// remaining rules.
func NewDetectRule(id int, pattern string) (DetectRule, error) {
	compiled, err := regexp.Compile(pattern)
	if err != nil {
		return DetectRule{}, fmt.Errorf("compile detect rule %d failed: %w", id, err)
	}
	return DetectRule{ID: id, Pattern: compiled}, nil
}

// AppendDetectRule appends the compiled rule and skips unusable patterns.
func AppendDetectRule(ruleList []DetectRule, id int, pattern string) []DetectRule {
	rule, err := NewDetectRule(id, pattern)
	if err != nil {
		log.Warnf("Skip invalid panel detect rule: %s", err)
		return ruleList
	}
	return append(ruleList, rule)
}

// LoadLocalRuleList reads the local rule list file shared by every adapter.
//
// Blank lines are ignored: an empty pattern compiles successfully and matches
// every domain, which used to turn a trailing newline into a block-everything
// rule. Unreadable files and invalid patterns are logged and skipped instead of
// terminating the process with log.Fatalf.
func LoadLocalRuleList(path string) []DetectRule {
	ruleList := make([]DetectRule, 0)
	if path == "" {
		return ruleList
	}

	file, err := os.Open(path)
	if err != nil {
		log.Warnf("Error when opening rule list file: %s", err)
		return ruleList
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			log.Warnf("Error when closing rule list file: %s", closeErr)
		}
	}()

	scanner := bufio.NewScanner(file)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		pattern := strings.TrimSpace(scanner.Text())
		if pattern == "" {
			continue
		}
		rule, err := NewDetectRule(-1, pattern)
		if err != nil {
			log.Warnf("Skip invalid local detect rule at line %d: %s", lineNumber, err)
			continue
		}
		ruleList = append(ruleList, rule)
	}
	if err := scanner.Err(); err != nil {
		log.Warnf("Error while reading rule list file: %s", err)
	}

	return ruleList
}
