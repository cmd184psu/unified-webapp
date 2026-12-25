package agentflow

import (
	"context"
	"sync/atomic"

	"cmd184psu/unified-webapp/internal/agentflow/api"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// laterAPI is how the engine reaches the API, which is built after it. Until then notices are dropped and checks
// stay here.
type laterAPI struct{ atomic.Pointer[api.API] }

func (l *laterAPI) publishRun(ev engine.RunEvent) {
	if a := l.Load(); a != nil {
		a.PublishRun(ev)
	}
}

func (l *laterAPI) notify() {
	if a := l.Load(); a != nil {
		a.Notify()
	}
}

func (l *laterAPI) checkAway(ctx context.Context, order engine.AwayCheck) ([]verify.CommandResult, error) {
	a := l.Load()
	if a == nil {
		return nil, engine.ErrNoOtherNode
	}
	return a.CheckAway(ctx, order)
}
