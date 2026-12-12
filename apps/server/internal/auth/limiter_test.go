package auth

import (
	"strconv"
	"testing"
	"time"
)

// TestLimiterEvictionKeepsBlockedKeys guards the eviction policy against being
// used to lift a lockout. The limiter keys on client IP plus login name, so an
// attacker who has burned their five attempts on one account could otherwise
// spray junk user names until the table overflows and their own blocked entry
// is dropped as the least recently seen.
func TestLimiterEvictionKeepsBlockedKeys(t *testing.T) {
	limiter := NewLoginLimiter(5, 15*time.Minute)
	now := time.Now()

	const victim = "10.0.0.1\x00victim"
	for i := 0; i < 5; i++ {
		limiter.Fail(victim, now)
	}
	if limiter.Allow(victim, now) {
		t.Fatal("victim key should be blocked after reaching the limit")
	}

	// Spray well past the hard cap, all inside the window so none of the
	// entries can be dropped for being stale.
	for i := 0; i < hardCap*2; i++ {
		key := "10.0.0.1\x00junk" + strconv.Itoa(i)
		now = now.Add(time.Millisecond)
		limiter.Allow(key, now)
		limiter.Fail(key, now)
	}

	if got := len(limiter.attempts); got > hardCap {
		t.Fatalf("attempts = %d, want the table bounded at %d", got, hardCap)
	}
	if limiter.Allow(victim, now) {
		t.Fatal("blocked key was evicted by the spray, lifting the lockout")
	}
}

func TestLimiterDropsStaleEntries(t *testing.T) {
	limiter := NewLoginLimiter(5, time.Minute)
	start := time.Now()
	for i := 0; i < softCap+1; i++ {
		limiter.Fail("key"+strconv.Itoa(i), start)
	}
	// One call past the window is enough to sweep every stale entry.
	limiter.Allow("fresh", start.Add(2*time.Minute))
	if got := len(limiter.attempts); got != 0 {
		t.Fatalf("attempts = %d, want stale entries dropped", got)
	}
}
