// Package errs classifies runtime errors into "fatal" (the process cannot
// continue) and "retryable" (the panel or the network is temporarily
// unavailable and the same operation may succeed later).
//
// The distinction matters for a panel backend: a panel that is briefly down
// must never take the proxy node offline, while a bad node type or an
// unreadable certificate must fail loudly and immediately instead of spinning
// forever in a retry loop.
package errs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
)

// Class is an error classification.
type Class int

const (
	// ClassFatal means the operation cannot succeed by retrying with the same
	// inputs (configuration is wrong, the node type is unsupported, ...).
	ClassFatal Class = iota
	// ClassRetryable means the operation failed for a transient reason.
	ClassRetryable
)

func (c Class) String() string {
	if c == ClassRetryable {
		return "retryable"
	}
	return "fatal"
}

type classified struct {
	class Class
	err   error
}

func (c *classified) Error() string { return c.err.Error() }
func (c *classified) Unwrap() error { return c.err }

// Fatal marks err as non-retryable. A nil error stays nil.
func Fatal(err error) error {
	if err == nil {
		return nil
	}
	return &classified{class: ClassFatal, err: err}
}

// Fatalff builds a fatal error from a format string.
func Fatalff(format string, args ...any) error {
	return Fatal(fmt.Errorf(format, args...))
}

// Retryable marks err as transient. A nil error stays nil.
func Retryable(err error) error {
	if err == nil {
		return nil
	}
	return &classified{class: ClassRetryable, err: err}
}

// Retryablef builds a retryable error from a format string.
func Retryablef(format string, args ...any) error {
	return Retryable(fmt.Errorf(format, args...))
}

// ClassOf returns the explicit classification of err. Errors that were never
// classified are inspected for well-known transient conditions before being
// reported as fatal.
func ClassOf(err error) Class {
	if err == nil {
		return ClassFatal
	}
	var c *classified
	if errors.As(err, &c) {
		return c.class
	}
	if IsTransient(err) {
		return ClassRetryable
	}
	return ClassFatal
}

// IsRetryable reports whether err may succeed if retried later.
func IsRetryable(err error) bool { return ClassOf(err) == ClassRetryable }

// IsTransient inspects err for conditions that are conventionally temporary:
// context cancellation/deadline, DNS failures, connection refused/reset,
// timeouts and truncated reads.
func IsTransient(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}

	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}

	// Error text matching is a last resort: the panel adapters wrap failures
	// from resty/HTTP and do not always preserve the underlying error type.
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"connection refused",
		"connection reset",
		"broken pipe",
		"no such host",
		"i/o timeout",
		"tls handshake timeout",
		"timeout awaiting response headers",
		"server misbehaving",
		"network is unreachable",
		"use of closed network connection",
		"temporarily unavailable",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// WrapPrefix adds context to err while preserving its classification.
func WrapPrefix(err error, format string, args ...any) error {
	if err == nil {
		return nil
	}
	wrapped := fmt.Errorf(format+": %w", append(args, err)...)
	if ClassOf(err) == ClassRetryable {
		return Retryable(wrapped)
	}
	return Fatal(wrapped)
}
