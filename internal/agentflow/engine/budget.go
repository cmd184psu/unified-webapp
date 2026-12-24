package engine

import (
	"context"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// Usage of an effort (R21): what the runners reported (tokens) and how long its stages ran (seconds,
// summed, so stages in parallel add up). It is counted and shown, and never stops or holds work.

// Budget is an effort's usage against its limits; a zero limit is no limit.
type Budget struct {
	Tokens       int64 `json:"tokens"`
	Seconds      int64 `json:"seconds"`
	TokenLimit   int64 `json:"token_limit"`
	SecondsLimit int64 `json:"seconds_limit"`
}

// Set reports whether any limit is configured.
func (b Budget) Set() bool { return b.TokenLimit > 0 || b.SecondsLimit > 0 }

// Exhausted says the usage has reached a limit someone noted.
func (b Budget) Exhausted() bool {
	return b.TokenLimit > 0 && b.Tokens >= b.TokenLimit || b.SecondsLimit > 0 && b.Seconds >= b.SecondsLimit
}

// Fraction is the largest used/limit ratio over the configured limits.
func (b Budget) Fraction() float64 {
	var f float64
	if b.TokenLimit > 0 {
		f = float64(b.Tokens) / float64(b.TokenLimit)
	}
	if b.SecondsLimit > 0 {
		if s := float64(b.Seconds) / float64(b.SecondsLimit); s > f {
			f = s
		}
	}
	return f
}

// usageTokens is the token count of one runner call: the total when the
// runner reports one, else input plus output.
func usageTokens(u *runner.Usage) int64 {
	if u == nil {
		return 0
	}
	if u.TotalTokens > 0 {
		return u.TotalTokens
	}
	return u.InputTokens + u.OutputTokens
}

// EffortBudget reads the effort's usage against its limits.
func (e *Engine) EffortBudget(ctx context.Context, ef model.Effort) (Budget, error) {
	b := Budget{TokenLimit: ef.BudgetTokens, SecondsLimit: ef.BudgetSeconds}
	tokens, seconds, err := e.deps.Store.EffortUsage(ctx, ef.ID, e.deps.Clock().UnixMilli())
	b.Tokens, b.Seconds = tokens, seconds
	return b, err
}
