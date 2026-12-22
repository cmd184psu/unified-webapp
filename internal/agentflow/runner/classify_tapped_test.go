package runner

import "testing"

// UNIFIED-197: a provider saying the key or account is used up is its own class, not a crash and not
// a retry-soon rate limit. The first message is the real one from effort 147, stage 2080 (Kilo).
func TestClassifyMessageUsageTapped(t *testing.T) {
	for _, tc := range []struct {
		name, msg string
		want      ErrClass
	}{
		{"kilo key limit", `422 {"error":{"message":"Key limit exceeded (daily limit). $250.06 of $250.00 used; resets 2026-12-22T00:00:00.000Z. Limit: Per-API key limit."}}`, ErrUsageTapped},
		{"out of credits", "You are out of credits", ErrUsageTapped},
		{"usage limit reached stays a rate limit", "Usage limit reached, try again later", ErrRateLimit},
		{"429 stays a rate limit", "HTTP 429 too many requests", ErrRateLimit},
		{"unreachable", "dial tcp: no such host", ErrUnreachable},
		{"unknown stays a crash", "something broke in an unexpected way", ErrCrash},
	} {
		if got := ClassifyMessage(tc.msg); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	if !ErrUsageTapped.Valid() {
		t.Error("usage_tapped must be a valid class")
	}
}

// "quota exceeded" alone is how providers phrase a per-minute limit, which lifts by itself; only the
// specific phrases below mean the key is used up until a stated reset (agy's own test expects the first
// one to stay a rate limit).
func TestQuotaExceededAloneStaysARateLimit(t *testing.T) {
	for _, msg := range []string{
		"quota exceeded: rate limit",
		"Quota exceeded for quota metric 'Requests' per minute",
		"quota reached, try again in 30 seconds",
	} {
		if got := ClassifyMessage(msg); got != ErrRateLimit {
			t.Fatalf("%q = %v, want rate_limit", msg, got)
		}
	}
	for _, msg := range []string{
		"Key limit exceeded (daily limit) $250.06 of $250.00 used; resets 2026-12-22T00:00:00.000Z",
		"insufficient quota",
		"you are out of credits",
	} {
		if got := ClassifyMessage(msg); got != ErrUsageTapped {
			t.Fatalf("%q = %v, want usage_tapped", msg, got)
		}
	}
}
