package auth

import (
	"sort"
	"sync"
	"time"
)

// softCap is when housekeeping starts; hardCap is the ceiling the table is
// forced back under once stale entries alone are not enough.
const (
	softCap = 1024
	hardCap = 4096
)

type loginAttempt struct {
	failures  int
	blockedAt time.Time
	lastSeen  time.Time
}

type LoginLimiter struct {
	mu       sync.Mutex
	attempts map[string]loginAttempt
	limit    int
	window   time.Duration
}

func NewLoginLimiter(limit int, window time.Duration) *LoginLimiter {
	return &LoginLimiter{attempts: make(map[string]loginAttempt), limit: limit, window: window}
}

func (limiter *LoginLimiter) Allow(key string, now time.Time) bool {
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	limiter.evictLocked(now)
	attempt, ok := limiter.attempts[key]
	if !ok {
		return true
	}
	if now.Sub(attempt.lastSeen) >= limiter.window {
		delete(limiter.attempts, key)
		return true
	}
	return attempt.failures < limiter.limit
}

func (limiter *LoginLimiter) Fail(key string, now time.Time) {
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	attempt := limiter.attempts[key]
	if attempt.failures == 0 || now.Sub(attempt.lastSeen) >= limiter.window {
		attempt = loginAttempt{blockedAt: now}
	}
	attempt.failures++
	attempt.lastSeen = now
	limiter.attempts[key] = attempt
}

// evictLocked keeps the attempt table bounded. Dropping entries whose window
// has elapsed is enough in normal operation, but a credential spray rotating
// source addresses or user names produces keys that are all still inside their
// window, so a hard ceiling is enforced as well. Callers must hold the mutex.
func (limiter *LoginLimiter) evictLocked(now time.Time) {
	if len(limiter.attempts) <= softCap {
		return
	}
	for key, item := range limiter.attempts {
		if now.Sub(item.lastSeen) >= limiter.window {
			delete(limiter.attempts, key)
		}
	}
	if len(limiter.attempts) <= hardCap {
		return
	}
	keys := make([]string, 0, len(limiter.attempts))
	for key := range limiter.attempts {
		keys = append(keys, key)
	}
	// Keys that already hit the limit sort last: evicting one would reset a
	// lockout, so an attacker could clear their own by spraying enough junk
	// user names to overflow the table. Within each group the least recently
	// seen go first.
	sort.Slice(keys, func(i, j int) bool {
		left, right := limiter.attempts[keys[i]], limiter.attempts[keys[j]]
		leftBlocked, rightBlocked := left.failures >= limiter.limit, right.failures >= limiter.limit
		if leftBlocked != rightBlocked {
			return rightBlocked
		}
		return left.lastSeen.Before(right.lastSeen)
	})
	// Trim back to the soft cap rather than just under the hard one, so the
	// next insert does not trigger another full sort under the lock.
	for _, key := range keys[:len(keys)-softCap] {
		delete(limiter.attempts, key)
	}
}

func (limiter *LoginLimiter) Success(key string) {
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	delete(limiter.attempts, key)
}
