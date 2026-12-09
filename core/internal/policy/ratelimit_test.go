package policy

import (
	"testing"
	"time"
)

// allowed counts the calls the limiter allows before its first refusal.
func allowed(l *Limiter) int {
	n := 0
	for {
		if ok, _ := l.Allow(); !ok {
			return n
		}
		n++
	}
}

// A refund gives back a token that was taken, but never grows the bucket
// past its capacity.
func TestLimiterRefundCapped(t *testing.T) {
	clock := time.Date(2026, 11, 12, 18, 0, 0, 0, time.UTC)
	now := func() time.Time { return clock }

	full := NewLimiter(Rate{N: 3, Per: time.Minute}, now)
	full.Refund()
	full.Refund()
	if n := allowed(full); n != 3 {
		t.Errorf("refunds on a full bucket: %d calls allowed, want the capacity 3", n)
	}

	l := NewLimiter(Rate{N: 3, Per: time.Minute}, now)
	if ok, _ := l.Allow(); !ok {
		t.Fatal("first call refused")
	}
	l.Refund()
	if n := allowed(l); n != 3 {
		t.Errorf("after a refunded call: %d calls allowed, want 3", n)
	}

	var nilLimiter *Limiter
	nilLimiter.Refund() // must not panic
}
