package mydispatcher

import (
	"context"
	"testing"

	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/transport"
)

func TestDispatchInvalidDestinationReturnsError(t *testing.T) {
	d := &DefaultDispatcher{}

	if _, err := d.Dispatch(context.Background(), net.Destination{}); err == nil {
		t.Fatal("want an error for an invalid destination")
	}
	if err := d.DispatchLink(context.Background(), net.Destination{}, &transport.Link{}); err == nil {
		t.Fatal("want an error for an invalid destination")
	}
}

func TestNewFakeDNSSnifferWithoutCore(t *testing.T) {
	// A context without an Xray instance used to panic through core.MustFromContext.
	if _, err := newFakeDNSSniffer(context.Background()); err == nil {
		t.Fatal("want an error when the FakeDNSEngine is unavailable")
	}
}

func TestInboundSourceIP(t *testing.T) {
	if got := inboundSourceIP(nil); got != "" {
		t.Fatalf("got %q for a nil inbound", got)
	}

	inbound := &session.Inbound{
		Source: net.Destination{
			Network: net.Network_TCP,
			Address: net.ParseAddress("192.0.2.10"),
		},
	}
	if got := inboundSourceIP(inbound); got != "192.0.2.10" {
		t.Fatalf("got %q, want 192.0.2.10", got)
	}

	// A domain source (or no source at all) yields no device identifier.
	domainInbound := &session.Inbound{
		Source: net.Destination{
			Network: net.Network_TCP,
			Address: net.ParseAddress("example.com"),
		},
	}
	if got := inboundSourceIP(domainInbound); got != "" {
		t.Fatalf("got %q for a domain source", got)
	}
	if got := inboundSourceIP(&session.Inbound{}); got != "" {
		t.Fatalf("got %q for an empty inbound", got)
	}
}

func TestCloseIsIdempotent(t *testing.T) {
	d := &DefaultDispatcher{}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
}
