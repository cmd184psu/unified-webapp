package opencode

import (
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// opencode 2.x error events carry type/message/status at the top of "error";
// a daily-allowance 429 must be a rate limit, not a crash (AF-7).
func TestOpencode2RateLimitEvent(t *testing.T) {
	var o outcome
	line := `{"type":"error","error":{"type":"provider.rate-limit","message":"Your organization has used its daily output token allowance","status":429}}`
	o.add([]byte(line))
	if !o.hasError || o.errClass != runner.ErrRateLimit || !strings.Contains(o.errMessage, "daily output token allowance") {
		t.Fatalf("hasError=%v class=%v msg=%q", o.hasError, o.errClass, o.errMessage)
	}
}

// The 1.x shape keeps working.
func TestOpencode1ErrorEvent(t *testing.T) {
	var o outcome
	o.add([]byte(`{"type":"error","error":{"name":"APIError","data":{"message":"slow down","statusCode":429}}}`))
	if o.errClass != runner.ErrRateLimit || o.errMessage != "slow down" {
		t.Fatalf("class=%v msg=%q", o.errClass, o.errMessage)
	}
}

func TestCredentialRejectionSanitizedBeforeEventDelivery(t *testing.T) {
	for _, line := range []string{
		`{"type":"error","error":{"type":"provider.auth","status":401,"message":"invalid api key: synthetic-secret"}}`,
		`{"type":"error","error":{"name":"ProviderAuthError","data":{"message":"synthetic-secret"}}}`,
		`{"type":"error","error":{"data":{"message":"Incorrect API key provided: synthetic-secret"}}}`,
	} {
		var log strings.Builder
		o, err := parseStream(strings.NewReader(line), &log, func(ev runner.Event) {
			if strings.Contains(ev.Text+string(ev.Raw), "synthetic-secret") {
				t.Error("callback exposed rejected credential")
			}
		})
		if err != nil || o.errClass != "credential_rejected" || strings.Contains(log.String()+o.errMessage, "synthetic-secret") {
			t.Errorf("unsafe or misclassified error: class=%s", o.errClass)
		}
	}
}

func TestCredentialClassificationPreservesOtherFailures(t *testing.T) {
	for _, tc := range []struct {
		line  string
		class runner.ErrClass
	}{
		{`{"type":"error","error":{"status":403,"message":"model unavailable: private model"}}`, runner.ErrCrash},
		{`{"type":"error","error":{"status":500,"message":"internal server error"}}`, runner.ErrCrash},
		{`{"type":"error","error":{"status":429,"message":"quota exceeded"}}`, runner.ErrRateLimit},
		{`{"type":"error","error":{"status":402,"message":"payment required"}}`, runner.ErrRateLimit},
		{`{"type":"error","error":{"status":400,"message":"You exceeded your current quota, please check your plan"}}`, runner.ErrRateLimit},
	} {
		var o outcome
		o.add([]byte(tc.line))
		if got := o.errClass; got != tc.class {
			t.Errorf("%s classified as %s", tc.line, got)
		}
	}
}

func TestUnrelatedProviderCrashWithCredentialStaysACrash(t *testing.T) {
	var log strings.Builder
	value := strings.Join([]string{"synthetic", "secret"}, "-")
	line := `{"type":"error","error":{"status":500,"message":"unexpected error","headers":{"Authorization":"Bearer ` + value + `"}}}`
	o, err := parseStream(strings.NewReader(line), &log, nil, value)
	if err != nil || o.errClass != runner.ErrCrash || strings.Contains(log.String()+o.errMessage+o.events[0].Text+string(o.events[0].Raw), value) {
		t.Fatal("unsafe or misclassified provider crash")
	}
}
