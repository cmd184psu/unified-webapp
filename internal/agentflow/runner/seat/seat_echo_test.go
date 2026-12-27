package seat

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// A seat that takes longer than the old fast-poll window to echo the line must still get it once.
func TestASlowEchoIsNotTypedTwice(t *testing.T) {
	script := filepath.Join(t.TempDir(), "slowseat.sh")
	body := `#!/bin/sh
echo "fake seat ready"
read -r line
sleep 0.3
echo "got: $line"
result=$(printf '%s\n' "$line" | sed -n 's/.*write \(.*RESULT\.json\) as.*/\1/p')
printf '{"status":"done","summary":"did it"}' > "$result"
while true; do sleep 1; done
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := &Adapter{
		Mux: func(context.Context) (mux.Multiplexer, error) { return fm, nil },
		Profiles: func(context.Context) map[string]Profile {
			return map[string]Profile{"fake": {Command: []string{"/bin/sh", script}, StartupWait: Duration(2 * time.Second), ReadyText: "fake seat ready"}}
		},
		Instance: "test-instance",
		Board:    &runner.SeatBoard{},
		Poll:     5 * time.Millisecond,
	}
	req := seatReq(t, "worker")
	o := get(t, runAsync(a, context.Background(), req))
	if o.err != nil {
		t.Fatalf("Run: %v", o.err)
	}
	if typed := fm.TypedInto(SessionName(req.Job)); len(typed) != 2 {
		t.Fatalf("typed %q; want the line and Enter once", typed)
	}
}
