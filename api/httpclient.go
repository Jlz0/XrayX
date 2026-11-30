package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-resty/resty/v2"
)

const (
	// DefaultHTTPTimeout is used when the panel config does not set a timeout.
	DefaultHTTPTimeout = 5 * time.Second
	// DefaultHTTPRetryCount keeps the historical retry budget of the adapters.
	DefaultHTTPRetryCount = 3
	// maxSnippetRunes bounds any panel payload embedded into an error or log line.
	maxSnippetRunes = 256
)

// ClientOption customises the shared resty client created by NewHTTPClient.
type ClientOption func(*resty.Client)

// WithBaseURL sets the panel base URL (host only, the adapters keep using the
// same absolute paths as before).
func WithBaseURL(baseURL string) ClientOption {
	return func(client *resty.Client) {
		if baseURL != "" {
			client.SetBaseURL(baseURL)
		}
	}
}

// WithQueryParams installs the query parameters every request of a panel carries.
func WithQueryParams(params map[string]string) ClientOption {
	return func(client *resty.Client) {
		if len(params) > 0 {
			client.SetQueryParams(params)
		}
	}
}

// WithHeaders installs the default headers of a panel.
func WithHeaders(headers map[string]string) ClientOption {
	return func(client *resty.Client) {
		if len(headers) > 0 {
			client.SetHeaders(headers)
		}
	}
}

// WithUserAgent overrides the user agent sent to the panel.
func WithUserAgent(userAgent string) ClientOption {
	return func(client *resty.Client) {
		if userAgent != "" {
			client.SetHeader("User-Agent", userAgent)
		}
	}
}

// NewHTTPClient builds the resty client shared by all panel adapters:
// configured timeout (or DefaultHTTPTimeout), the historical retry budget with
// an idempotency aware condition, and a logger that redacts credentials.
//
// Panel specific request behaviour (base URL, headers, query parameters) is
// injected through ClientOption so each adapter keeps sending byte identical
// requests.
func NewHTTPClient(cfg *Config, options ...ClientOption) *resty.Client {
	client := resty.New()
	client.SetRetryCount(DefaultHTTPRetryCount)
	client.AddRetryCondition(retryOnTransientFailure)
	client.SetLogger(newRedactingLogger())
	client.SetTimeout(httpTimeout(cfg))
	client.OnError(onRequestError)

	for _, option := range options {
		if option == nil {
			continue
		}
		option(client)
	}

	return client
}

// httpTimeout resolves the timeout of a panel config.
func httpTimeout(cfg *Config) time.Duration {
	if cfg != nil && cfg.Timeout > 0 {
		return time.Duration(cfg.Timeout) * time.Second
	}
	return DefaultHTTPTimeout
}

// retryOnTransientFailure only retries requests that are safe to replay.
//
// Replaying a non idempotent report (traffic, online users, illegal users)
// after a 5xx or a half finished request makes the panel account the same data
// twice, while the caller keeps its counters when an error is returned and
// simply reports again on the next tick. 429 is safe to retry for every method
// because the request was rejected without being processed.
func retryOnTransientFailure(res *resty.Response, err error) bool {
	if res == nil {
		return false
	}
	if res.StatusCode() == httpStatusTooManyRequests {
		return true
	}
	if res.StatusCode() >= 500 || err != nil {
		return isIdempotentMethod(res.Request)
	}
	return false
}

const httpStatusTooManyRequests = 429

func isIdempotentMethod(req *resty.Request) bool {
	if req == nil {
		return false
	}
	switch req.Method {
	case "GET", "HEAD", "OPTIONS", "TRACE":
		return true
	default:
		return false
	}
}

// onRequestError keeps the historical logging behaviour (only retry exhausted
// errors are printed) but never writes credentials into the log.
func onRequestError(_ *resty.Request, err error) {
	var responseErr *resty.ResponseError
	if errors.As(err, &responseErr) && responseErr.Err != nil {
		log.Print(RedactSecrets(responseErr.Err.Error()))
	}
}

// CheckHTTPResponse validates the transport level result of a panel request.
//
// It replaces the `if err != nil { ... }; if res.StatusCode() > 400 { ... }`
// preamble that each adapter repeated, and closes two gaps of the old copies:
// a nil *resty.Response is reported instead of panicking, and status 400 is
// treated as an HTTP error (the old `> 400` check let it through to the panel
// specific `ret`/`status` validation).
func CheckHTTPResponse(res *resty.Response, url string, err error) error {
	if err != nil {
		return fmt.Errorf("request %s failed: %w", url, RedactError(err))
	}
	if res == nil {
		return fmt.Errorf("request %s failed: empty response", url)
	}
	if statusCode := res.StatusCode(); statusCode >= 400 {
		return fmt.Errorf("request %s failed: http status %d, body: %s", url, statusCode, SanitizeBody(res.Body()))
	}
	return nil
}

// redactedError keeps the error chain reachable while hiding credentials from
// Error(). net/http errors embed the full request URL, which carries the panel
// token as a query parameter.
type redactedError struct {
	message string
	err     error
}

func (e *redactedError) Error() string { return e.message }

func (e *redactedError) Unwrap() error { return e.err }

// RedactError returns err unchanged when it carries no secret, otherwise a
// wrapper whose Error() is redacted but whose chain still satisfies
// errors.Is/errors.As.
func RedactError(err error) error {
	if err == nil {
		return nil
	}
	message := err.Error()
	redacted := RedactSecrets(message)
	if redacted == message {
		return err
	}
	return &redactedError{message: redacted, err: err}
}

// AssembleURL builds the URL used in error messages for a panel request.
func AssembleURL(baseURL, path string) string {
	return baseURL + path
}

var (
	// key=value pairs carrying a credential, both query strings and headers.
	secretPairRe = regexp.MustCompile(`(?i)\b(key|mukey|token|password|passwd|secret|apikey|api_key|authorization)(\s*[=:]\s*)([^&\s,;'"}\]]*)`)
	// JSON members carrying a credential or a user identifier.
	secretJSONRe = regexp.MustCompile(`(?i)("(?:uuid|password|passwd|secret|token|key|apikey|api_key|vmess_uid)"\s*:\s*")([^"]*)(")`)
	// Bare UUIDs (VMess/VLESS user id) are user identifiers too.
	uuidRe = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
)

// MaskSecret keeps a short prefix/suffix so operators can still correlate a
// credential across log lines without exposing it.
func MaskSecret(secret string) string {
	if secret == "" {
		return ""
	}
	runes := []rune(secret)
	if len(runes) <= 8 {
		return strings.Repeat("*", len(runes))
	}
	return string(runes[:2]) + strings.Repeat("*", 6) + string(runes[len(runes)-2:])
}

// RedactSecrets removes panel credentials and user identifiers from a string
// before it reaches a log line or an error message.
func RedactSecrets(text string) string {
	if text == "" {
		return text
	}
	text = secretJSONRe.ReplaceAllStringFunc(text, func(match string) string {
		parts := secretJSONRe.FindStringSubmatch(match)
		return parts[1] + MaskSecret(parts[2]) + parts[3]
	})
	text = secretPairRe.ReplaceAllStringFunc(text, func(match string) string {
		parts := secretPairRe.FindStringSubmatch(match)
		return parts[1] + parts[2] + MaskSecret(parts[3])
	})
	return uuidRe.ReplaceAllStringFunc(text, MaskSecret)
}

// SanitizeBody truncates and redacts a panel payload so error messages never
// contain a full response body (which carries user UUIDs and passwords).
func SanitizeBody(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	text := string(body)
	if utf8.RuneCountInString(text) > maxSnippetRunes {
		text = string([]rune(text)[:maxSnippetRunes]) + "...(truncated)"
	}
	return RedactSecrets(text)
}

// SanitizeJSON is the json.RawMessage flavour of SanitizeBody.
func SanitizeJSON(raw json.RawMessage) string {
	return SanitizeBody(raw)
}

// redactingLogger wraps the default resty logger; the debug output produced by
// Debug() contains the full request URL (with the panel token) and the response
// body (with user UUIDs), so it is redacted before being printed.
type redactingLogger struct {
	logger *log.Logger
}

func newRedactingLogger() resty.Logger {
	return &redactingLogger{logger: log.New(os.Stderr, "", log.LstdFlags)}
}

func (l *redactingLogger) Errorf(format string, values ...interface{}) {
	l.print("[ERROR] RESTY ", format, values...)
}

func (l *redactingLogger) Warnf(format string, values ...interface{}) {
	l.print("[WARN] RESTY ", format, values...)
}

func (l *redactingLogger) Debugf(format string, values ...interface{}) {
	l.print("[DEBUG] RESTY ", format, values...)
}

func (l *redactingLogger) print(prefix, format string, values ...interface{}) {
	message := format
	if len(values) > 0 {
		message = fmt.Sprintf(format, values...)
	}
	l.logger.Print(prefix + RedactSecrets(message))
}
