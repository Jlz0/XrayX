// Package logging centralises log setup and log-output hygiene for XrayX.
//
// Two rules are enforced here:
//  1. one place decides level/format/caller reporting, so every package logs in
//     the same style and the format can be switched globally;
//  2. secrets never reach the log. Panel API keys, user UUIDs/passwords and
//     certificate private keys are the values that most often leak through
//     "dump the whole struct" debugging, so all redaction helpers live here.
package logging

import (
	"fmt"
	"strings"

	log "github.com/sirupsen/logrus"
)

// Format selects the log encoder.
type Format string

const (
	// FormatText is the human readable default.
	FormatText Format = "text"
	// FormatJSON emits one JSON object per line, suitable for collectors.
	FormatJSON Format = "json"
)

// Setup applies level/format/caller configuration to the standard logger.
//
// Supported levels mirror XrayR's configuration file so existing config.yml
// files keep working: none, error, warning, info, debug. "none" disables all
// XrayX-side logging output and leaves only what Xray-core writes to files.
func Setup(level string, format string, withCaller bool) error {
	lvl, err := parseLevel(level)
	if err != nil {
		return err
	}
	log.SetLevel(lvl)

	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", string(FormatText):
		log.SetFormatter(&log.TextFormatter{
			FullTimestamp:   true,
			TimestampFormat: "2006-01-02 15:04:05",
		})
	case string(FormatJSON):
		log.SetFormatter(&log.JSONFormatter{
			TimestampFormat: "2006-01-02T15:04:05.000Z07:00",
			FieldMap: log.FieldMap{
				log.FieldKeyTime:  "ts",
				log.FieldKeyLevel: "level",
				log.FieldKeyMsg:   "msg",
			},
		})
	default:
		return fmt.Errorf("unsupported log format %q (supported: text, json)", format)
	}

	log.SetReportCaller(withCaller)
	return nil
}

// parseLevel maps the configuration values used by XrayR/XrayX onto logrus
// levels. Unknown non-empty values are rejected instead of silently defaulting,
// because a typo in "Level: debug" silently disabling debug output is hard to
// diagnose in production.
func parseLevel(level string) (log.Level, error) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "", "info":
		return log.InfoLevel, nil
	case "none", "off", "silent":
		return log.PanicLevel, nil // suppress everything below panic
	case "error":
		return log.ErrorLevel, nil
	case "warn", "warning":
		return log.WarnLevel, nil
	case "debug":
		return log.DebugLevel, nil
	case "trace":
		return log.TraceLevel, nil
	default:
		return log.InfoLevel, fmt.Errorf("unsupported log level %q (supported: none, error, warning, info, debug, trace)", level)
	}
}

// RedactSecret masks a secret while keeping a short fingerprint that allows
// correlating two log lines that refer to the same key without disclosing it.
func RedactSecret(secret string) string {
	if secret == "" {
		return ""
	}
	n := len(secret)
	switch {
	case n <= 4:
		return "****"
	case n <= 8:
		return secret[:1] + "****" + secret[n-1:]
	default:
		return secret[:3] + "****" + secret[n-2:]
	}
}

// RedactMap returns a copy of m with the listed keys redacted. The input map is
// never modified so callers can keep using it.
func RedactMap(m map[string]string, keys ...string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	for _, k := range keys {
		for existing := range out {
			if strings.EqualFold(existing, k) {
				out[existing] = RedactSecret(out[existing])
			}
		}
	}
	return out
}
