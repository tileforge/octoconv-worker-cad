package convert

import (
	"container/list"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type stepCacheLimits struct {
	entries int
	bytes   int64
	ttl     time.Duration
}

func defaultStepCacheLimits() stepCacheLimits {
	return stepCacheLimits{entries: 1, bytes: 64 << 20, ttl: time.Minute}
}

// STEPPreviewCacheFromEnv reads the worker-wide limits once, before serving
// assignments. Zero in any limit disables hashing and retention entirely.
func STEPPreviewCacheFromEnv() (*STEPPreviewCache, error) {
	limits := defaultStepCacheLimits()
	const entries = "CAD_STEP_CACHE_MAX_ENTRIES"
	const mib = "CAD_STEP_CACHE_MAX_MIB"
	const ttl = "CAD_STEP_CACHE_TTL"
	if raw := strings.TrimSpace(os.Getenv(entries)); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("%s must be a non-negative integer", entries)
		}
		limits.entries = n
	}
	if raw := strings.TrimSpace(os.Getenv(mib)); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 || n > math.MaxInt64>>20 {
			return nil, fmt.Errorf("%s must be a non-negative whole number of MiB that fits in int64 bytes", mib)
		}
		limits.bytes = n << 20
	}
	if raw := strings.TrimSpace(os.Getenv(ttl)); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d < 0 {
			return nil, fmt.Errorf("%s must be a non-negative duration such as 60s or 15m", ttl)
		}
		limits.ttl = d
	}
	if limits.entries == 0 || limits.bytes == 0 || limits.ttl == 0 {
		return nil, nil
	}
	return &STEPPreviewCache{config: limits}, nil
}

// STEPPreviewCache owns immutable STEP geometry for one worker session.
// Its zero value preserves the original one-entry, 64 MiB, one-minute policy.
type STEPPreviewCache struct {
	config    stepCacheLimits
	mu        sync.Mutex
	entries   map[stepKey]*stepCacheEntry
	recent    list.List // Most recently used first.
	deadlines list.List // Fixed TTL makes insertion order also expiry order.
	used      int64
	timer     *time.Timer
}

type stepCacheEntry struct {
	geometry         *stepGeometry
	expires          time.Time
	recent, deadline *list.Element
}

func (c *STEPPreviewCache) limits() stepCacheLimits {
	if c.config == (stepCacheLimits{}) {
		return defaultStepCacheLimits()
	}
	return c.config
}

func (g *stepGeometry) size() int64 {
	return int64(len(g.mesh)) + int64(len(g.metadata))
}

func (c *STEPPreviewCache) get(key stepKey) *stepGeometry {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireLocked(time.Now())
	e := c.entries[key]
	if e == nil {
		return nil
	}
	c.recent.MoveToFront(e.recent)
	return e.geometry
}

func (c *STEPPreviewCache) removeLocked(e *stepCacheEntry) {
	delete(c.entries, e.geometry.key)
	c.recent.Remove(e.recent)
	c.deadlines.Remove(e.deadline)
	c.used -= e.geometry.size()
}

func (c *STEPPreviewCache) expireLocked(now time.Time) {
	for c.deadlines.Len() > 0 {
		e := c.deadlines.Front().Value.(*stepCacheEntry)
		if now.Before(e.expires) {
			break
		}
		c.removeLocked(e)
	}
}

// At most one timer is needed. Eviction can only move the next expiry
// later, so an early wakeup simply checks the new oldest entry.
func (c *STEPPreviewCache) armLocked() {
	if c.timer != nil || c.deadlines.Len() == 0 {
		return
	}
	next := c.deadlines.Front().Value.(*stepCacheEntry).expires
	var timer *time.Timer
	timer = time.AfterFunc(time.Until(next), func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		// Clear may have stopped this timer as it fired.
		if c.timer != timer {
			return
		}
		c.timer = nil
		c.expireLocked(time.Now())
		c.armLocked()
	})
	c.timer = timer
}

func (c *STEPPreviewCache) store(g *stepGeometry) {
	limits := c.limits()
	size := g.size()
	if size > limits.bytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	c.expireLocked(now)
	if c.entries == nil {
		c.entries = make(map[stepKey]*stepCacheEntry)
	}
	if old := c.entries[g.key]; old != nil {
		c.removeLocked(old)
	}
	for len(c.entries) >= limits.entries || c.used > limits.bytes-size {
		c.removeLocked(c.recent.Back().Value.(*stepCacheEntry))
	}
	e := &stepCacheEntry{geometry: g, expires: now.Add(limits.ttl)}
	e.recent = c.recent.PushFront(e)
	e.deadline = c.deadlines.PushBack(e)
	c.entries[g.key] = e
	c.used += size
	c.armLocked()
}

// Clear releases all retained entries when the owning worker session ends.
func (c *STEPPreviewCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.entries = nil
	c.recent.Init()
	c.deadlines.Init()
	c.used = 0
}
