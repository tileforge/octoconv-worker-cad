package convert

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestSTEPPreviewCacheConfiguration(t *testing.T) {
	const count, budget, ttl = "CAD_STEP_CACHE_MAX_ENTRIES", "CAD_STEP_CACHE_MAX_MIB", "CAD_STEP_CACHE_TTL"
	for _, key := range []string{count, budget, ttl} {
		t.Setenv(key, "")
	}
	cache, err := STEPPreviewCacheFromEnv()
	if err != nil || cache == nil || cache.limits() != (stepCacheLimits{1, 64 << 20, time.Minute}) {
		t.Fatalf("defaults: %v %v", cache, err)
	}
	t.Setenv(count, "20")
	t.Setenv(budget, "512")
	t.Setenv(ttl, "15m")
	cache, err = STEPPreviewCacheFromEnv()
	if err != nil || cache == nil || cache.limits() != (stepCacheLimits{20, 512 << 20, 15 * time.Minute}) {
		t.Fatalf("custom: %v %v", cache, err)
	}
	for _, key := range []string{count, budget, ttl} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "0")
			cache, err := STEPPreviewCacheFromEnv()
			if err != nil || cache != nil {
				t.Fatalf("zero should disable reuse: %v %v", cache, err)
			}
			cache.Clear()
			worker := CADRenderConverter{}.WithSTEPPreviewCache(cache, strings.Repeat("a", 64))
			if worker.reuse != nil {
				t.Fatal("disabled cache still reads input")
			}
		})
	}
	for _, tc := range []struct{ key, value string }{
		{count, "-1"}, {count, "1.5"}, {budget, "512MB"}, {budget, "8796093022208"}, {budget, "-2"}, {ttl, "-1s"}, {ttl, "15"}, {ttl, "invalid"},
	} {
		t.Run(tc.key+"/"+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if _, err := STEPPreviewCacheFromEnv(); err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("invalid setting %s: %v", tc.key, err)
			}
		})
	}
}

func geometryFixture(id string, size int) *stepGeometry {
	return &stepGeometry{key: stepKey{scope: id}, mesh: make([]byte, size-1), metadata: []byte{1}}
}

func checkCache(t *testing.T, c *STEPPreviewCache, bytes int64, keys ...string) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) != len(keys) || c.recent.Len() != len(keys) || c.deadlines.Len() != len(keys) || c.used != bytes {
		t.Fatalf("entries=%d recent=%d deadlines=%d bytes=%d, want %v and %d", len(c.entries), c.recent.Len(), c.deadlines.Len(), c.used, keys, bytes)
	}
	i := 0
	for el := c.recent.Front(); el != nil; el = el.Next() {
		e := el.Value.(*stepCacheEntry)
		if e.geometry.key.scope != keys[i] || c.entries[e.geometry.key] != e || e.deadline.Value != e {
			t.Fatalf("wrong LRU entry %d, want %s", i, keys[i])
		}
		i++
	}
}

func TestSTEPPreviewCacheLRU(t *testing.T) {
	cache := &STEPPreviewCache{config: stepCacheLimits{2, 10, time.Minute}}
	t.Cleanup(cache.Clear)
	a, b, c := geometryFixture("a", 3), geometryFixture("b", 4), geometryFixture("c", 2)
	cache.store(a)
	cache.store(b)
	if cache.get(a.key) != a {
		t.Fatal("expected hit on a")
	}
	cache.store(c)
	checkCache(t, cache, 5, "c", "a")
	if cache.get(b.key) != nil {
		t.Fatal("b survived count eviction")
	}
	cache.store(geometryFixture("a", 8))
	checkCache(t, cache, 10, "a", "c")
	cache.store(geometryFixture("a", 11))
	checkCache(t, cache, 10, "a", "c")
	if cache.get(a.key).size() != 8 {
		t.Fatal("oversized replacement disturbed prior entry")
	}
	cache.store(geometryFixture("d", 10))
	checkCache(t, cache, 10, "d")
	cache.Clear()
	checkCache(t, cache, 0)
}

func TestSTEPPreviewCacheByteLimit(t *testing.T) {
	cache := &STEPPreviewCache{config: stepCacheLimits{10, 10, time.Minute}}
	t.Cleanup(cache.Clear)
	a, b := geometryFixture("a", 4), geometryFixture("b", 3)
	cache.store(a)
	cache.store(b)
	cache.get(a.key)
	cache.store(geometryFixture("c", 6))
	checkCache(t, cache, 10, "c", "a")
	cache.store(geometryFixture("d", 8))
	checkCache(t, cache, 8, "d")
}

func TestSTEPPreviewCacheExpiryAndReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &STEPPreviewCache{config: stepCacheLimits{2, 10, time.Minute}}
		defer c.Clear()
		a, b := geometryFixture("a", 3), geometryFixture("b", 4)
		c.store(a)
		time.Sleep(30 * time.Second)
		c.store(b)
		c.get(a.key)
		checkCache(t, c, 7, "a", "b")
		time.Sleep(30 * time.Second)
		synctest.Wait()
		checkCache(t, c, 4, "b")
		if c.get(a.key) != nil {
			t.Fatal("hit extended the deadline")
		}
		c.store(geometryFixture("b", 5))
		time.Sleep(31 * time.Second)
		synctest.Wait()
		checkCache(t, c, 5, "b")
		time.Sleep(29 * time.Second)
		synctest.Wait()
		checkCache(t, c, 0)
		if c.timer != nil {
			t.Fatal("idle cache retained timer")
		}
		c.store(a)
		c.Clear()
		time.Sleep(10 * time.Second)
		c.store(b)
		time.Sleep(50 * time.Second)
		synctest.Wait()
		checkCache(t, c, 4, "b")
	})
}

func TestSTEPPreviewCacheConcurrentAccess(t *testing.T) {
	c := &STEPPreviewCache{config: stepCacheLimits{3, 96, time.Millisecond}}
	t.Cleanup(c.Clear)
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			for j := range 100 {
				g := geometryFixture(strconv.Itoa((i+j)%5), 32)
				c.store(g)
				if hit := c.get(g.key); hit != nil && hit.key != g.key {
					t.Error("cross-key hit")
				}
				if j%23 == 0 {
					c.Clear()
				}
			}
		})
	}
	wg.Wait()
	c.Clear()
	checkCache(t, c, 0)
}
