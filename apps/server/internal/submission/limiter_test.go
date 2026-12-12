package submission

import (
	"strconv"
	"testing"
	"time"
)

func TestAllowPracticeBoundsDistinctKeys(t *testing.T) {
	service := NewService(nil)
	now := time.Now()
	for index := 0; index < practiceAttemptHardCap+100; index++ {
		if !service.allowPractice("unknown-"+strconv.Itoa(index), now) {
			t.Fatalf("distinct key %d was unexpectedly rate limited", index)
		}
	}
	if got := len(service.practiceAttempts); got > practiceAttemptHardCap {
		t.Fatalf("practice limiter retained %d keys, want at most %d", got, practiceAttemptHardCap)
	}
}
