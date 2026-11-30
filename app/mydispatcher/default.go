package mydispatcher

//go:generate go run github.com/xtls/xray-core/common/errors/errorgen

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/xtls/xray-core/app/dispatcher"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/log"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/dns"
	"github.com/xtls/xray-core/features/outbound"
	"github.com/xtls/xray-core/features/policy"
	"github.com/xtls/xray-core/features/routing"
	routingSession "github.com/xtls/xray-core/features/routing/session"
	"github.com/xtls/xray-core/features/stats"
	"github.com/xtls/xray-core/transport"
	"github.com/xtls/xray-core/transport/pipe"

	"github.com/Jlz0/XrayX/common/limiter"
	"github.com/Jlz0/XrayX/common/rule"
)

var errSniffingTimeout = newError("timeout on sniffing")

// sniffReadTimeout is how long the sniffer waits for the first payload.
const sniffReadTimeout = 100 * time.Millisecond

type cachedReader struct {
	sync.Mutex
	reader *pipe.Reader
	cache  buf.MultiBuffer
}

// Cache reads whatever is available within sniffReadTimeout and copies the
// buffered bytes into b for sniffing.
func (r *cachedReader) Cache(b *buf.Buffer) {
	// A timeout simply means "no more data in the sniffing window"; the error is
	// only used to decide whether new bytes arrived, so it is not propagated.
	mb, _ := r.reader.ReadMultiBufferTimeout(sniffReadTimeout)
	r.Lock()
	if !mb.IsEmpty() {
		// The second return value is the emptied source buffer, which is not needed.
		r.cache, _ = buf.MergeMulti(r.cache, mb)
	}
	b.Clear()
	rawBytes := b.Extend(buf.Size)
	n := r.cache.Copy(rawBytes)
	b.Resize(0, int32(n))
	r.Unlock()
}

func (r *cachedReader) readInternal() buf.MultiBuffer {
	r.Lock()
	defer r.Unlock()

	if r.cache != nil && !r.cache.IsEmpty() {
		mb := r.cache
		r.cache = nil
		return mb
	}

	return nil
}

func (r *cachedReader) ReadMultiBuffer() (buf.MultiBuffer, error) {
	mb := r.readInternal()
	if mb != nil {
		return mb, nil
	}

	return r.reader.ReadMultiBuffer()
}

func (r *cachedReader) ReadMultiBufferTimeout(timeout time.Duration) (buf.MultiBuffer, error) {
	mb := r.readInternal()
	if mb != nil {
		return mb, nil
	}

	return r.reader.ReadMultiBufferTimeout(timeout)
}

func (r *cachedReader) Interrupt() {
	r.Lock()
	if r.cache != nil {
		r.cache = buf.ReleaseMulti(r.cache)
	}
	r.Unlock()
	r.reader.Interrupt()
}

// DefaultDispatcher is a custom implementation that embeds the official dispatcher
// and adds XrayX-specific features like rate limiting and rule management.
type DefaultDispatcher struct {
	*dispatcher.DefaultDispatcher
	ohm         outbound.Manager
	router      routing.Router
	policy      policy.Manager
	stats       stats.Manager
	dns         dns.Client
	fdns        dns.FakeDNSEngine
	Limiter     *limiter.Limiter
	RuleManager *rule.Manager

	closeOnce sync.Once
	closeErr  error
}

func init() {
	common.Must(common.RegisterConfig((*Config)(nil), func(ctx context.Context, config interface{}) (interface{}, error) {
		// First create the official dispatcher
		officialDispatcher := new(dispatcher.DefaultDispatcher)
		d := &DefaultDispatcher{
			DefaultDispatcher: officialDispatcher,
		}

		if err := core.RequireFeatures(ctx, func(om outbound.Manager, router routing.Router, pm policy.Manager, sm stats.Manager, dc dns.Client) error {
			core.OptionalFeatures(ctx, func(fdns dns.FakeDNSEngine) {
				d.fdns = fdns
			})
			// Initialize the official dispatcher with an empty config
			dispatcherConfig := &dispatcher.Config{
				Settings: &dispatcher.SessionConfig{},
			}
			if err := officialDispatcher.Init(dispatcherConfig, om, router, pm, sm); err != nil {
				return err
			}
			// Initialize our custom fields
			return d.Init(config.(*Config), om, router, pm, sm, dc)
		}); err != nil {
			return nil, err
		}
		return d, nil
	}))
}

// Init initializes DefaultDispatcher.
func (d *DefaultDispatcher) Init(config *Config, om outbound.Manager, router routing.Router, pm policy.Manager, sm stats.Manager, dns dns.Client) error {
	d.ohm = om
	d.router = router
	d.policy = pm
	d.stats = sm
	d.dns = dns
	// Keep existing state when Init is called again: the limiter holds the live
	// per-user state and must not be dropped silently.
	if d.Limiter == nil {
		d.Limiter = limiter.New()
	}
	if d.RuleManager == nil {
		d.RuleManager = rule.New()
	}
	return nil
}

// Type implements common.HasType for registering as a separate feature, not overriding core dispatcher.
func (*DefaultDispatcher) Type() interface{} {
	return Type()
}

// Start implements common.Runnable.
func (*DefaultDispatcher) Start() error {
	return nil
}

// Close implements common.Closable. It releases the limiter resources (redis
// clients, device caches) and is safe to call more than once.
func (d *DefaultDispatcher) Close() error {
	d.closeOnce.Do(func() {
		if d.Limiter != nil {
			d.closeErr = d.Limiter.Close()
		}
	})
	return d.closeErr
}

// inboundSourceIP returns the source IP of an inbound session, or "" when it is
// unknown (no source, not an IP literal, ...).
func inboundSourceIP(inbound *session.Inbound) string {
	if inbound == nil {
		return ""
	}
	source := inbound.Source
	if !source.IsValid() {
		return ""
	}
	if !source.Address.Family().IsIP() {
		return ""
	}
	ip := source.Address.IP()
	if ip == nil {
		return ""
	}
	return ip.String()
}

// userCounter returns the traffic counter of a user, registering it on demand.
// A registration failure is logged and never breaks the connection.
func (d *DefaultDispatcher) userCounter(ctx context.Context, user *protocol.MemoryUser, tag, direction string) stats.Counter {
	if d.stats == nil || user == nil {
		return nil
	}
	name := "user>>>" + user.Email + ">>>traffic>>>" + direction
	// Xray-core v25.11+ moved the package-level helper onto the manager.
	counter, err := d.stats.GetOrRegisterCounter(name)
	if err != nil {
		errors.LogDebug(ctx, "register traffic counter failed: tag=", tag, " direction=", direction, " err=", err)
		return nil
	}
	return counter
}

func (d *DefaultDispatcher) getLink(ctx context.Context) (*transport.Link, *transport.Link, error) {
	opt := pipe.OptionsFromContext(ctx)
	uplinkReader, uplinkWriter := pipe.New(opt...)
	downlinkReader, downlinkWriter := pipe.New(opt...)

	inboundLink := &transport.Link{
		Reader: downlinkReader,
		Writer: uplinkWriter,
	}

	outboundLink := &transport.Link{
		Reader: uplinkReader,
		Writer: downlinkWriter,
	}

	sessionInbound := session.InboundFromContext(ctx)
	var user *protocol.MemoryUser
	var tag, sourceIP string
	if sessionInbound != nil {
		// Disable splice copy so that traffic always passes through the user-space
		// statistics and rate limiting path.
		sessionInbound.CanSpliceCopy = 3
		user = sessionInbound.User
		tag = sessionInbound.Tag
		sourceIP = inboundSourceIP(sessionInbound)
	}

	if user == nil || len(user.Email) == 0 {
		return inboundLink, outboundLink, nil
	}

	// Speed Limit and Device Limit
	bucket, ok, reject := d.Limiter.GetUserBucket(tag, user.Email, sourceIP)
	if reject {
		errors.LogWarning(ctx, "device limit reached: tag=", tag, " user=", user.Email)
		common.Close(outboundLink.Writer)
		common.Close(inboundLink.Writer)
		common.Interrupt(outboundLink.Reader)
		common.Interrupt(inboundLink.Reader)
		return nil, nil, newError("device limit reached: ", user.Email)
	}
	if ok {
		inboundLink.Writer = d.Limiter.RateWriter(inboundLink.Writer, bucket)
		outboundLink.Writer = d.Limiter.RateWriter(outboundLink.Writer, bucket)
	}

	if d.policy != nil {
		p := d.policy.ForLevel(user.Level)
		if p.Stats.UserUplink {
			if c := d.userCounter(ctx, user, tag, "uplink"); c != nil {
				inboundLink.Writer = &SizeStatWriter{
					Counter: c,
					Writer:  inboundLink.Writer,
				}
			}
		}
		if p.Stats.UserDownlink {
			if c := d.userCounter(ctx, user, tag, "downlink"); c != nil {
				outboundLink.Writer = &SizeStatWriter{
					Counter: c,
					Writer:  outboundLink.Writer,
				}
			}
		}
	}

	return inboundLink, outboundLink, nil
}

func (d *DefaultDispatcher) shouldOverride(ctx context.Context, result SniffResult, request session.SniffingRequest, destination net.Destination) bool {
	domain := result.Domain()
	// Xray-core v25.11+ replaced the []string list with a geodata.DomainMatcher,
	// which also supports suffix and keyword rules instead of exact matches.
	if request.ExcludeForDomain != nil && request.ExcludeForDomain.MatchAny(strings.ToLower(domain)) {
		return false
	}
	protocolString := result.Protocol()
	if resComp, ok := result.(SnifferResultComposite); ok {
		protocolString = resComp.ProtocolForDomainResult()
	}
	for _, p := range request.OverrideDestinationForProtocol {
		if strings.HasPrefix(protocolString, p) || strings.HasPrefix(p, protocolString) {
			return true
		}
		if fkr0, ok := d.fdns.(dns.FakeDNSEngineRev0); ok && protocolString != "bittorrent" && p == "fakedns" &&
			destination.Address.Family().IsIP() && fkr0.IsIPInIPPool(destination.Address) {
			errors.LogInfo(ctx, "Using sniffer ", protocolString, " since the fake DNS missed")
			return true
		}
		if resultSubset, ok := result.(SnifferIsProtoSubsetOf); ok {
			if resultSubset.IsProtoSubsetOf(p) {
				return true
			}
		}
	}

	return false
}

// Dispatch implements routing.Dispatcher.
func (d *DefaultDispatcher) Dispatch(ctx context.Context, destination net.Destination) (*transport.Link, error) {
	if !destination.IsValid() {
		return nil, newError("Dispatcher: Invalid destination.")
	}
	outbounds := session.OutboundsFromContext(ctx)
	if len(outbounds) == 0 {
		outbounds = []*session.Outbound{{}}
		ctx = session.ContextWithOutbounds(ctx, outbounds)
	}
	ob := outbounds[len(outbounds)-1]
	ob.OriginalTarget = destination
	ob.Target = destination
	content := session.ContentFromContext(ctx)
	if content == nil {
		content = new(session.Content)
		ctx = session.ContextWithContent(ctx, content)
	}

	inbound, outbound, err := d.getLink(ctx)
	if err != nil {
		return nil, err
	}
	if !content.SniffingRequest.Enabled {
		go d.routedDispatch(ctx, outbound, destination)
	} else {
		go d.dispatchWithSniffing(ctx, destination, outbound, content, ob)
	}
	return inbound, nil
}

// DispatchLink implements routing.Dispatcher.
func (d *DefaultDispatcher) DispatchLink(ctx context.Context, destination net.Destination, outbound *transport.Link) error {
	if !destination.IsValid() {
		return newError("Dispatcher: Invalid destination.")
	}
	outbounds := session.OutboundsFromContext(ctx)
	if len(outbounds) == 0 {
		outbounds = []*session.Outbound{{}}
		ctx = session.ContextWithOutbounds(ctx, outbounds)
	}
	ob := outbounds[len(outbounds)-1]
	ob.OriginalTarget = destination
	ob.Target = destination
	content := session.ContentFromContext(ctx)
	if content == nil {
		content = new(session.Content)
		ctx = session.ContextWithContent(ctx, content)
	}
	if !content.SniffingRequest.Enabled {
		go d.routedDispatch(ctx, outbound, destination)
	} else {
		go d.dispatchWithSniffing(ctx, destination, outbound, content, ob)
	}

	return nil
}

// dispatchWithSniffing sniffes the outbound stream, rewrites the destination
// when a rule matches and finally routes the stream. Dispatch and DispatchLink
// share it so both paths stay identical.
func (d *DefaultDispatcher) dispatchWithSniffing(ctx context.Context, destination net.Destination, outbound *transport.Link, content *session.Content, ob *session.Outbound) {
	sniffingRequest := content.SniffingRequest

	pipeReader, ok := outbound.Reader.(*pipe.Reader)
	if !ok {
		// The reader is not a pipe reader (another app injected its own reader):
		// sniffing is impossible, forward the stream unchanged instead of panicking.
		errors.LogDebug(ctx, "skip sniffing: outbound reader is not a pipe reader")
		d.routedDispatch(ctx, outbound, destination)
		return
	}

	cReader := &cachedReader{reader: pipeReader}
	outbound.Reader = cReader

	result, err := sniffer(ctx, cReader, sniffingRequest.MetadataOnly, destination.Network)
	if err == nil {
		content.Protocol = result.Protocol()
	}
	if err == nil && d.shouldOverride(ctx, result, sniffingRequest, destination) {
		domain := result.Domain()
		errors.LogInfo(ctx, "sniffed domain: ", domain)
		destination.Address = net.ParseAddress(domain)
		if sniffingRequest.RouteOnly && result.Protocol() != "fakedns" {
			ob.RouteTarget = destination
		} else {
			ob.Target = destination
		}
	}
	d.routedDispatch(ctx, outbound, destination)
}

func sniffer(ctx context.Context, cReader *cachedReader, metadataOnly bool, network net.Network) (SniffResult, error) {
	payload := buf.New()
	defer payload.Release()

	sniffer := NewSniffer(ctx)

	metaresult, metadataErr := sniffer.SniffMetadata(ctx)

	if metadataOnly {
		return metaresult, metadataErr
	}

	contentResult, contentErr := func() (SniffResult, error) {
		totalAttempt := 0
		for {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			default:
				totalAttempt++
				if totalAttempt > 2 {
					return nil, errSniffingTimeout
				}

				cReader.Cache(payload)
				if !payload.IsEmpty() {
					result, err := sniffer.Sniff(ctx, payload.Bytes(), network)
					if err != common.ErrNoClue {
						return result, err
					}
				}
				if payload.IsFull() {
					return nil, errUnknownContent
				}
			}
		}
	}()
	if contentErr != nil && metadataErr == nil {
		return metaresult, nil
	}
	if contentErr == nil && metadataErr == nil {
		return CompositeResult(metaresult, contentResult), nil
	}
	return contentResult, contentErr
}

func (d *DefaultDispatcher) routedDispatch(ctx context.Context, link *transport.Link, destination net.Destination) {
	// Note: dns.HostsLookup interface has been removed in Xray-core v25.10.15
	// The hosts lookup functionality is now handled internally by the DNS client
	// Previous code for hosts lookup has been removed to maintain compatibility
	// with the new Xray-core version

	var handler outbound.Handler

	// Check if domain and protocol hit the rule. The inbound session is absent
	// when the dispatcher is driven by another app, so it must be checked.
	sessionInbound := session.InboundFromContext(ctx)
	if d.RuleManager != nil && sessionInbound != nil && sessionInbound.User != nil {
		if d.RuleManager.Detect(sessionInbound.Tag, destination.String(), sessionInbound.User.Email) {
			errors.LogWarning(ctx, "destination rejected by audit rule: tag=", sessionInbound.Tag,
				" user=", sessionInbound.User.Email, " destination=", destination)
			common.Close(link.Writer)
			common.Interrupt(link.Reader)
			return
		}
	}

	routingLink := routingSession.AsRoutingContext(ctx)
	inTag := ""
	if routingLink != nil {
		inTag = routingLink.GetInboundTag()
	}
	isPickRoute := 0
	if forcedOutboundTag := session.GetForcedOutboundTagFromContext(ctx); forcedOutboundTag != "" {
		ctx = session.SetForcedOutboundTagToContext(ctx, "")
		if h := d.ohm.GetHandler(forcedOutboundTag); h != nil {
			isPickRoute = 1
			errors.LogInfo(ctx, "taking platform initialized detour [", forcedOutboundTag, "] for [", destination, "]")
			handler = h
		} else {
			errors.LogError(ctx, "non existing tag for platform initialized detour: ", forcedOutboundTag)
			common.Close(link.Writer)
			common.Interrupt(link.Reader)
			return
		}
	} else if d.router != nil && routingLink != nil {
		if route, err := d.router.PickRoute(routingLink); err == nil {
			outTag := route.GetOutboundTag()
			if h := d.ohm.GetHandler(outTag); h != nil {
				isPickRoute = 2
				errors.LogInfo(ctx, "taking detour [", outTag, "] for [", destination, "]")
				handler = h
			} else {
				errors.LogWarning(ctx, "non existing outTag: ", outTag)
			}
		} else {
			errors.LogInfo(ctx, "default route for ", destination)
		}
	}

	if handler == nil {
		handler = d.ohm.GetHandler(inTag) // Default outbound handler tag should be as same as the inbound tag
	}

	// If there is no outbound with tag as same as the inbound tag
	if handler == nil {
		handler = d.ohm.GetDefaultHandler()
	}

	if handler == nil {
		errors.LogInfo(ctx, "default outbound handler not exist")
		common.Close(link.Writer)
		common.Interrupt(link.Reader)
		return
	}

	if accessMessage := log.AccessMessageFromContext(ctx); accessMessage != nil {
		if tag := handler.Tag(); tag != "" {
			if inTag == "" {
				accessMessage.Detour = tag
			} else if isPickRoute == 1 {
				accessMessage.Detour = inTag + " ==> " + tag
			} else if isPickRoute == 2 {
				accessMessage.Detour = inTag + " -> " + tag
			} else {
				accessMessage.Detour = inTag + " >> " + tag
			}
		}
		log.Record(accessMessage)
	}

	handler.Dispatch(ctx, link)
}
