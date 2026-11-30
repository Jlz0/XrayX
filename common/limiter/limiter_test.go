package limiter

import (
	"context"
	"strconv"
	"sync"

	"testing"

	"github.com/xtls/xray-core/common/buf"
	"golang.org/x/time/rate"

	"github.com/Jlz0/XrayX/api"
)

func TestUserKeyRoundTrip(t *testing.T) {
	key := BuildUserKey("node-a", "user@example.com", 42)
	if key != "node-a|user@example.com|42" {
		t.Fatalf("unexpected key: %q", key)
	}

	tag, email, uid, err := ParseUserKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if tag != "node-a" || email != "user@example.com" || uid != 42 {
		t.Fatalf("unexpected parse result: %q %q %d", tag, email, uid)
	}

	// The email part may itself contain the separator.
	weird := BuildUserKey("n1", "a|b", 7)
	tag, email, uid, err = ParseUserKey(weird)
	if err != nil {
		t.Fatal(err)
	}
	if tag != "n1" || email != "a|b" || uid != 7 {
		t.Fatalf("unexpected parse result: %q %q %d", tag, email, uid)
	}

	if _, _, _, err := ParseUserKey("no-separator"); err == nil {
		t.Fatal("want error for a key without separator")
	}
	if _, _, _, err := ParseUserKey("tag|email|not-a-number"); err == nil {
		t.Fatal("want error for a non numeric uid")
	}
}

func TestAddInboundLimiterNilUserList(t *testing.T) {
	l := New()
	defer func() {
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
	}()

	if err := l.AddInboundLimiter("tag", 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := l.AddInboundLimiter("", 0, nil, nil); err == nil {
		t.Fatal("want error for an empty tag")
	}

	// Unknown user: no speed limit, no rejection.
	if _, ok, reject := l.GetUserBucket("tag", BuildUserKey("tag", "u", 1), "1.2.3.4"); ok || reject {
		t.Fatalf("unexpected result ok=%v reject=%v", ok, reject)
	}

	if err := l.UpdateInboundLimiter("missing", &[]api.UserInfo{{}}); err == nil {
		t.Fatal("want error for an unknown inbound")
	}
	if err := l.DeleteInboundLimiter("tag"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.GetOnlineDevice("tag"); err == nil {
		t.Fatal("want error for a deleted inbound")
	}
	// Close must be idempotent.
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceLimitConcurrent(t *testing.T) {
	l := New()
	defer l.Close()

	users := []api.UserInfo{{UID: 1, Email: "u", DeviceLimit: 2}}
	if err := l.AddInboundLimiter("tag", 0, &users, nil); err != nil {
		t.Fatal(err)
	}
	userKey := BuildUserKey("tag", "u", 1)

	var mu sync.Mutex
	var acceptedIPs []string
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ip := "10.0.0." + strconv.Itoa(i)
			_, _, reject := l.GetUserBucket("tag", userKey, ip)
			if !reject {
				mu.Lock()
				acceptedIPs = append(acceptedIPs, ip)
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()

	accepted := len(acceptedIPs)
	if accepted != 2 {
		t.Fatalf("accepted %d devices, want 2", accepted)
	}

	// An already registered IP must not consume another slot.
	if _, _, reject := l.GetUserBucket("tag", userKey, acceptedIPs[0]); reject {
		t.Fatal("known device rejected")
	}

	online, err := l.GetOnlineDevice("tag")
	if err != nil {
		t.Fatal(err)
	}
	if len(*online) != 2 {
		t.Fatalf("got %d online devices, want 2", len(*online))
	}
	// The report resets the table.
	online, err = l.GetOnlineDevice("tag")
	if err != nil {
		t.Fatal(err)
	}
	if len(*online) != 0 {
		t.Fatalf("got %d online devices after reset, want 0", len(*online))
	}
}

func TestUpdateInboundLimiterAppliesSpeedLimit(t *testing.T) {
	l := New()
	defer l.Close()

	users := []api.UserInfo{{UID: 1, Email: "u"}}
	if err := l.AddInboundLimiter("tag", 0, &users, nil); err != nil {
		t.Fatal(err)
	}
	userKey := BuildUserKey("tag", "u", 1)

	if _, ok, _ := l.GetUserBucket("tag", userKey, "1.1.1.1"); ok {
		t.Fatal("unexpected speed limit before update")
	}

	updated := []api.UserInfo{{UID: 1, Email: "u", SpeedLimit: 1024}}
	if err := l.UpdateInboundLimiter("tag", &updated); err != nil {
		t.Fatal(err)
	}
	bucket, ok, reject := l.GetUserBucket("tag", userKey, "1.1.1.1")
	if !ok || reject || bucket == nil {
		t.Fatalf("unexpected result ok=%v reject=%v bucket=%v", ok, reject, bucket)
	}

	// Releasing the limit again removes the bucket instead of keeping a stale one.
	released := []api.UserInfo{{UID: 1, Email: "u", SpeedLimit: 0}}
	if err := l.UpdateInboundLimiter("tag", &released); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := l.GetUserBucket("tag", userKey, "1.1.1.1"); ok {
		t.Fatal("speed limit still applied after release")
	}
}

func TestRateWriterChunksLargerThanBurst(t *testing.T) {
	l := New()
	limiter := rate.NewLimiter(rate.Limit(100000), 1000)

	// Without chunking, a request larger than the burst is rejected outright.
	if err := limiter.WaitN(context.Background(), 4000); err == nil {
		t.Fatal("expected the unbounded wait to exceed the burst")
	}

	writer := l.RateWriter(buf.Discard, limiter)
	mb := buf.MergeBytes(nil, make([]byte, 4000))
	if err := writer.WriteMultiBuffer(mb); err != nil {
		t.Fatalf("write larger than burst failed: %v", err)
	}
	closer, ok := writer.(interface{ Close() error })
	if !ok {
		t.Fatal("rate writer is not closable")
	}
	if err := closer.Close(); err != nil {
		t.Fatal(err)
	}
	// Close is idempotent.
	if err := closer.Close(); err != nil {
		t.Fatal(err)
	}
}
