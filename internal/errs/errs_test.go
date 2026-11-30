package errs

import (
	"context"
	"errors"
	"net"
	"testing"
)

func TestClassOfExplicit(t *testing.T) {
	if ClassOf(nil) != ClassFatal {
		t.Errorf("nil error should be treated as fatal context, got %v", ClassOf(nil))
	}
	if ClassOf(Fatal(errors.New("boom"))) != ClassFatal {
		t.Error("Fatal() must classify as fatal")
	}
	if ClassOf(Retryable(errors.New("boom"))) != ClassRetryable {
		t.Error("Retryable() must classify as retryable")
	}
	if ClassOf(Fatalff("node %d", 1)) != ClassFatal {
		t.Error("Fatalff must classify as fatal")
	}
	if ClassOf(Retryablef("panel %s", "x")) != ClassRetryable {
		t.Error("Retryablef must classify as retryable")
	}
}

func TestClassOfTransient(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want Class
	}{
		{"deadline", context.DeadlineExceeded, ClassRetryable},
		{"canceled", context.Canceled, ClassRetryable},
		{"refused", errors.New("dial tcp 127.0.0.1:9: connect: connection refused"), ClassRetryable},
		{"dns", &net.DNSError{Err: "no such host", Name: "example.invalid", IsNotFound: true}, ClassRetryable},
		{"timeout", &timeoutError{}, ClassRetryable},
		{"unknown", errors.New("unsupported node type: Foo"), ClassFatal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassOf(tc.err); got != tc.want {
				t.Fatalf("ClassOf(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestIsRetryable(t *testing.T) {
	if IsRetryable(Retryable(errors.New("x"))) != true {
		t.Error("explicit retryable must be retryable")
	}
	if IsRetryable(errors.New("config is wrong")) != false {
		t.Error("plain error must not be retryable")
	}
}

func TestWrapPrefixKeepsClass(t *testing.T) {
	base := Retryable(errors.New("dial tcp: connection refused"))
	wrapped := WrapPrefix(base, "fetch node %d", 7)
	if !IsRetryable(wrapped) {
		t.Errorf("wrapped retryable lost its class: %v", wrapped)
	}
	if !errors.Is(wrapped, base) {
		t.Error("wrap must keep the error chain intact")
	}
	if got, want := wrapped.Error(), "fetch node 7: dial tcp: connection refused"; got != want {
		t.Errorf("message = %q, want %q", got, want)
	}

	if WrapPrefix(nil, "x") != nil {
		t.Error("wrapping nil must stay nil")
	}
	if IsRetryable(WrapPrefix(errors.New("bad type"), "build %s", "plan")) {
		t.Error("wrapped fatal must stay fatal")
	}
}

func TestFatalNil(t *testing.T) {
	var err error
	if Fatal(err) != nil || Retryable(err) != nil {
		t.Error("classifying a nil error must return nil")
	}
}

func TestClassString(t *testing.T) {
	if ClassFatal.String() != "fatal" || ClassRetryable.String() != "retryable" {
		t.Error("unexpected class strings")
	}
}

// timeoutError implements net.Error with Timeout() == true.
type timeoutError struct{}

func (e *timeoutError) Error() string   { return "i/o timeout" }
func (e *timeoutError) Timeout() bool   { return true }
func (e *timeoutError) Temporary() bool { return true }
