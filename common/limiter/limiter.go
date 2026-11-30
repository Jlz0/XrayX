// Package limiter is to control the links that go into the dispatcher
package limiter

import (
	"context"
	stderrors "errors"
	"sync"
	"time"

	"github.com/eko/gocache/lib/v4/cache"
	"github.com/eko/gocache/lib/v4/marshaler"
	"github.com/eko/gocache/lib/v4/store"
	goCacheStore "github.com/eko/gocache/store/go_cache/v4"
	redisStore "github.com/eko/gocache/store/redis/v4"
	goCache "github.com/patrickmn/go-cache"
	"github.com/redis/go-redis/v9"
	xerrors "github.com/xtls/xray-core/common/errors"
	"golang.org/x/time/rate"

	"github.com/Jlz0/XrayX/api"
)

const (
	// defaultGlobalLimitExpiry is used when the panel does not configure a
	// sensible expiry for the global device counter.
	defaultGlobalLimitExpiry = time.Hour
	// defaultGlobalLimitTimeout is used when the panel does not configure a
	// cache timeout. A zero timeout would cancel every cache request.
	defaultGlobalLimitTimeout = 5 * time.Second
	// maxRateBurst bounds the burst of a rate.Limiter: burst is an int while the
	// configured speed is an uint64, so a huge configuration value would overflow.
	maxRateBurst uint64 = 1<<31 - 1
)

// UserInfo is the per-user limit configuration of an inbound.
type UserInfo struct {
	UID         int
	SpeedLimit  uint64
	DeviceLimit int
}

// onlineDevices tracks the online devices (IP) of a single user.
//
// It replaces the plain *sync.Map used before: the device limit needs an atomic
// "count then insert" step, otherwise two concurrent new connections both see a
// count below the limit and both are accepted.
type onlineDevices struct {
	mu  sync.Mutex
	ips map[string]int // Key: IP, value: UID
}

func newOnlineDevices() *onlineDevices {
	return &onlineDevices{ips: make(map[string]int)}
}

// add registers ip for the user. It reports whether the device is accepted and
// the resulting device count. limit <= 0 means unlimited.
func (d *onlineDevices) add(ip string, uid, limit int) (bool, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.ips[ip]; ok {
		return true, len(d.ips)
	}
	if limit > 0 && len(d.ips) >= limit {
		return false, len(d.ips)
	}
	d.ips[ip] = uid
	return true, len(d.ips)
}

// snapshot returns a copy of the current device table.
func (d *onlineDevices) snapshot() map[string]int {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]int, len(d.ips))
	for ip, uid := range d.ips {
		out[ip] = uid
	}
	return out
}

// InboundInfo holds all limiter state of one inbound.
type InboundInfo struct {
	Tag            string
	NodeSpeedLimit uint64
	UserInfo       *sync.Map // Key: BuildUserKey(tag, email, uid), value: UserInfo
	BucketHub      *sync.Map // Key: BuildUserKey(tag, email, uid), value: *rate.Limiter
	UserOnlineIP   *sync.Map // Key: BuildUserKey(tag, email, uid), value: *onlineDevices
	GlobalLimit    struct {
		config         *GlobalDeviceLimitConfig
		globalOnlineIP *marshaler.Marshaler
		// mu serialises the read-modify-write cycle on the shared cache so that
		// concurrent connections cannot overwrite each other's IP records.
		mu sync.Mutex
	}

	// redisClient is owned by this inbound and released together with it.
	redisClient *redis.Client
	closeOnce   sync.Once
	closeErr    error
}

// close releases the resources owned by the inbound. It is idempotent.
func (i *InboundInfo) close() error {
	if i == nil {
		return nil
	}
	i.closeOnce.Do(func() {
		if i.redisClient != nil {
			i.closeErr = i.redisClient.Close()
			i.redisClient = nil
		}
	})
	return i.closeErr
}

// lookupUser returns the configured limits of a user key.
func (i *InboundInfo) lookupUser(userKey string) (userLimit uint64, deviceLimit, uid int) {
	v, ok := i.UserInfo.Load(userKey)
	if !ok {
		return 0, 0, 0
	}
	u, ok := v.(UserInfo)
	if !ok {
		return 0, 0, 0
	}
	return u.SpeedLimit, u.DeviceLimit, u.UID
}

// trackDevice records the source IP of a connection and enforces the local
// device limit. An empty ip means the source address is unknown, in which case
// device accounting is skipped instead of counting a bogus device.
func (i *InboundInfo) trackDevice(userKey, ip string, uid, deviceLimit int) bool {
	if ip == "" {
		return true
	}
	value, ok := i.UserOnlineIP.Load(userKey)
	if !ok {
		fresh := newOnlineDevices()
		actual, loaded := i.UserOnlineIP.LoadOrStore(userKey, fresh)
		if !loaded {
			value = fresh
		} else {
			value = actual
		}
	}
	devices, ok := value.(*onlineDevices)
	if !ok || devices == nil {
		// Never panic on an unexpected value; behave as "no device limit".
		return true
	}
	accepted, _ := devices.add(ip, uid, deviceLimit)
	return accepted
}

// bucket returns the rate limiter bucket of a user, creating it on first use.
func (i *InboundInfo) bucket(userKey string, limit uint64) *rate.Limiter {
	if v, ok := i.BucketHub.Load(userKey); ok {
		if b, ok := v.(*rate.Limiter); ok {
			return b
		}
	}
	burst := clampBurst(limit)
	created := rate.NewLimiter(rate.Limit(burst), burst)
	if v, loaded := i.BucketHub.LoadOrStore(userKey, created); loaded {
		if b, ok := v.(*rate.Limiter); ok {
			return b
		}
		i.BucketHub.Store(userKey, created)
	}
	return created
}

// Limiter manages the per-inbound limiters.
type Limiter struct {
	InboundInfo *sync.Map // Key: Tag, Value: *InboundInfo

	closeOnce sync.Once
	closeErr  error
}

// New returns an empty Limiter.
func New() *Limiter {
	return &Limiter{
		InboundInfo: new(sync.Map),
	}
}

// Close releases every resource owned by the limiter, including redis clients.
// It is idempotent.
func (l *Limiter) Close() error {
	if l == nil {
		return nil
	}
	l.closeOnce.Do(func() {
		var firstErr error
		l.InboundInfo.Range(func(key, value any) bool {
			l.InboundInfo.Delete(key)
			if info, ok := value.(*InboundInfo); ok {
				if err := info.close(); err != nil && firstErr == nil {
					firstErr = err
				}
			}
			return true
		})
		l.closeErr = firstErr
	})
	return l.closeErr
}

// AddInboundLimiter registers (or replaces) the limiter state of an inbound.
//
// The new state is built completely before it is exposed, so a concurrent
// reader either sees the previous complete state or the new complete state.
// Resources of a replaced inbound are released after the swap.
func (l *Limiter) AddInboundLimiter(tag string, nodeSpeedLimit uint64, userList *[]api.UserInfo, globalLimitCfg *GlobalDeviceLimitConfig) error {
	if tag == "" {
		return stderrors.New("limiter: empty inbound tag")
	}
	inboundInfo := &InboundInfo{
		Tag:            tag,
		NodeSpeedLimit: nodeSpeedLimit,
		UserInfo:       new(sync.Map),
		BucketHub:      new(sync.Map),
		UserOnlineIP:   new(sync.Map),
	}

	if globalLimitCfg != nil && globalLimitCfg.Enable {
		// Work on a copy: the config object is owned by the controller and must
		// not be mutated here.
		cfg := *globalLimitCfg
		normalizeGlobalLimit(&cfg)
		inboundInfo.GlobalLimit.config = &cfg

		// init local store. cleanupInterval is 0 on purpose: a positive value
		// starts a janitor goroutine that can never be stopped by the caller, so
		// every config reload would leak a goroutine. go-cache still drops
		// expired entries lazily on Get.
		gs := goCacheStore.NewGoCache(goCache.New(time.Duration(cfg.Expiry)*time.Second, 0))

		// init redis store
		client := redis.NewClient(&redis.Options{
			Network:  cfg.RedisNetwork,
			Addr:     cfg.RedisAddr,
			Username: cfg.RedisUsername,
			Password: cfg.RedisPassword,
			DB:       cfg.RedisDB,
		})
		inboundInfo.redisClient = client
		rs := redisStore.NewRedis(client, store.WithExpiration(time.Duration(cfg.Expiry)*time.Second))

		// init chained cache. First use local go-cache, if go-cache is nil, then use redis cache
		cacheManager := cache.NewChain[any](
			cache.New[any](gs), // go-cache is priority
			cache.New[any](rs),
		)
		inboundInfo.GlobalLimit.globalOnlineIP = marshaler.New(cacheManager)
	}

	if userList != nil {
		for _, u := range *userList {
			inboundInfo.UserInfo.Store(BuildUserKey(tag, u.Email, u.UID), UserInfo{
				UID:         u.UID,
				SpeedLimit:  u.SpeedLimit,
				DeviceLimit: u.DeviceLimit,
			})
		}
	}

	// Replace the old inbound info atomically, then release its resources.
	if old, loaded := l.InboundInfo.Swap(tag, inboundInfo); loaded {
		if oldInfo, ok := old.(*InboundInfo); ok {
			if err := oldInfo.close(); err != nil {
				xerrors.LogErrorInner(context.Background(), err, "limiter: close replaced inbound tag="+tag)
			}
		}
	}
	return nil
}

// UpdateInboundLimiter updates the user limits of an existing inbound.
func (l *Limiter) UpdateInboundLimiter(tag string, updatedUserList *[]api.UserInfo) error {
	value, ok := l.InboundInfo.Load(tag)
	if !ok {
		return stderrors.New("no such inbound in limiter: " + tag)
	}
	inboundInfo, ok := value.(*InboundInfo)
	if !ok || inboundInfo == nil {
		return stderrors.New("limiter: invalid inbound state for tag: " + tag)
	}
	if updatedUserList == nil {
		return nil
	}
	for _, u := range *updatedUserList {
		key := BuildUserKey(tag, u.Email, u.UID)
		// Publish the new configuration first, then refresh the existing bucket so
		// that a new connection never sees a limit without a matching bucket.
		inboundInfo.UserInfo.Store(key, UserInfo{
			UID:         u.UID,
			SpeedLimit:  u.SpeedLimit,
			DeviceLimit: u.DeviceLimit,
		})
		limit := determineRate(inboundInfo.NodeSpeedLimit, u.SpeedLimit)
		if limit > 0 {
			burst := clampBurst(limit)
			if v, ok := inboundInfo.BucketHub.Load(key); ok {
				if bucket, ok := v.(*rate.Limiter); ok {
					bucket.SetLimit(rate.Limit(burst))
					bucket.SetBurst(burst)
				}
			}
		} else {
			inboundInfo.BucketHub.Delete(key)
		}
	}
	return nil
}

// DeleteInboundLimiter removes an inbound and releases the resources it owns.
func (l *Limiter) DeleteInboundLimiter(tag string) error {
	value, loaded := l.InboundInfo.LoadAndDelete(tag)
	if !loaded {
		return nil
	}
	if inboundInfo, ok := value.(*InboundInfo); ok {
		if err := inboundInfo.close(); err != nil {
			xerrors.LogWarning(context.Background(), "limiter: close inbound resources, tag=", tag, " err=", err)
		}
	}
	return nil
}

// GetOnlineDevice returns the online devices collected since the previous call
// and resets them.
func (l *Limiter) GetOnlineDevice(tag string) (*[]api.OnlineUser, error) {
	onlineUser := make([]api.OnlineUser, 0)

	value, ok := l.InboundInfo.Load(tag)
	if !ok {
		return nil, stderrors.New("no such inbound in limiter: " + tag)
	}
	inboundInfo, ok := value.(*InboundInfo)
	if !ok || inboundInfo == nil {
		return nil, stderrors.New("limiter: invalid inbound state for tag: " + tag)
	}

	// Clear the speed limiter buckets of users that are offline.
	inboundInfo.BucketHub.Range(func(key, _ interface{}) bool {
		userKey, ok := key.(string)
		if !ok {
			return true
		}
		if _, exists := inboundInfo.UserOnlineIP.Load(userKey); !exists {
			inboundInfo.BucketHub.Delete(userKey)
		}
		return true
	})

	inboundInfo.UserOnlineIP.Range(func(key, _ interface{}) bool {
		userKey, ok := key.(string)
		if !ok {
			return true
		}
		// Detach the device table atomically so that connections arriving during
		// the report are accounted in a fresh table instead of being lost.
		detached, loaded := inboundInfo.UserOnlineIP.LoadAndDelete(userKey)
		if !loaded {
			return true
		}
		devices, ok := detached.(*onlineDevices)
		if !ok || devices == nil {
			return true
		}
		for ip, uid := range devices.snapshot() {
			onlineUser = append(onlineUser, api.OnlineUser{UID: uid, IP: ip})
		}
		return true
	})

	return &onlineUser, nil
}

// GetUserBucket returns the rate limiter bucket of a user and whether the
// connection must be rejected because of the device limit.
//
// email is the unified user key, i.e. BuildUserKey(tag, panelEmail, uid), which
// is also protocol.User.Email. ip is the source address of the connection; an
// empty ip disables the device accounting of this connection.
func (l *Limiter) GetUserBucket(tag string, email string, ip string) (limiter *rate.Limiter, SpeedLimit bool, Reject bool) {
	value, ok := l.InboundInfo.Load(tag)
	if !ok {
		xerrors.LogDebug(context.Background(), "limiter: inbound not found, tag=", tag)
		return nil, false, false
	}
	inboundInfo, ok := value.(*InboundInfo)
	if !ok || inboundInfo == nil {
		xerrors.LogDebug(context.Background(), "limiter: invalid inbound state, tag=", tag)
		return nil, false, false
	}

	nodeLimit := inboundInfo.NodeSpeedLimit
	userLimit, deviceLimit, uid := inboundInfo.lookupUser(email)

	// Local device limit
	if !inboundInfo.trackDevice(email, ip, uid, deviceLimit) {
		return nil, false, true
	}

	// Global limit
	if inboundInfo.GlobalLimit.config != nil && inboundInfo.GlobalLimit.config.Enable {
		if reject := globalLimit(inboundInfo, email, uid, ip, deviceLimit); reject {
			return nil, false, true
		}
	}

	// Speed limit
	limit := determineRate(nodeLimit, userLimit) // Determine the speed limit rate
	if limit == 0 {
		return nil, false, false
	}
	return inboundInfo.bucket(email, limit), true, false
}

// globalLimit enforces the device limit shared through the cache (go-cache +
// redis). The read-modify-write cycle is serialised and the write is performed
// synchronously, so a device that was just counted is visible to the next
// connection.
func globalLimit(inboundInfo *InboundInfo, userKey string, uid int, ip string, deviceLimit int) bool {
	cfg := inboundInfo.GlobalLimit.config
	mgr := inboundInfo.GlobalLimit.globalOnlineIP
	if cfg == nil || mgr == nil || ip == "" {
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.Timeout)*time.Second)
	defer cancel()

	inboundInfo.GlobalLimit.mu.Lock()
	defer inboundInfo.GlobalLimit.mu.Unlock()

	ipMap := &map[string]int{}
	if _, err := mgr.Get(ctx, userKey, ipMap); err != nil {
		var notFound *store.NotFound
		if !stderrors.As(err, &notFound) {
			// Cache unavailable: fail open instead of dropping the connection.
			xerrors.LogErrorInner(context.Background(), err, "limiter: read global device cache")
			return false
		}
		ipMap = &map[string]int{}
	}

	if _, exists := (*ipMap)[ip]; exists {
		return false
	}
	// Reject before inserting, otherwise a limit of N would accept N+1 devices.
	if deviceLimit > 0 && len(*ipMap) >= deviceLimit {
		return true
	}
	(*ipMap)[ip] = uid
	if err := mgr.Set(ctx, userKey, ipMap); err != nil {
		xerrors.LogErrorInner(context.Background(), err, "limiter: write global device cache")
	}
	return false
}

// normalizeGlobalLimit fills sane defaults for a zero/negative configuration.
func normalizeGlobalLimit(cfg *GlobalDeviceLimitConfig) {
	if cfg.Expiry <= 0 {
		cfg.Expiry = int(defaultGlobalLimitExpiry / time.Second)
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = int(defaultGlobalLimitTimeout / time.Second)
	}
}

// clampBurst converts a configured speed into a valid rate.Limiter burst.
func clampBurst(limit uint64) int {
	if limit > maxRateBurst {
		return int(maxRateBurst)
	}
	return int(limit)
}

// determineRate returns the minimum non-zero rate
func determineRate(nodeLimit, userLimit uint64) (limit uint64) {
	if nodeLimit == 0 || userLimit == 0 {
		if nodeLimit > userLimit {
			return nodeLimit
		} else if nodeLimit < userLimit {
			return userLimit
		} else {
			return 0
		}
	} else {
		if nodeLimit > userLimit {
			return userLimit
		} else if nodeLimit < userLimit {
			return nodeLimit
		} else {
			return nodeLimit
		}
	}
}
