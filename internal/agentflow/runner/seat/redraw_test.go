package seat

import (
	"context"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// cutSeat is a seat whose lowest line, the one that names the model, was cut off by a window. It comes back when the
// program draws its screen again, if it can.
type cutSeat struct {
	*fakeMenu
	cut, comesBack bool
	redrawn        int
}

func (c *cutSeat) Capture(ctx context.Context, name string, history int) (string, error) {
	screen, err := c.fakeMenu.Capture(ctx, name, history)
	if !c.cut || c.MenuOpen() {
		return screen, err
	}
	var kept []string
	for _, line := range strings.Split(screen, "\n") {
		if !strings.Contains(line, "/model to change") && !strings.Contains(line, "Chat: New chat") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n"), err
}

func (c *cutSeat) Redraw(context.Context, string) error {
	c.redrawn++
	c.cut = c.cut && !c.comesBack
	return nil
}

// claimsCut claims a cut-off seat on Beam for a job of DeepSeek.
func claimsCut(t *testing.T, comesBack bool) (*cutSeat, error) {
	t.Helper()
	_, fm := menuSeat(t)
	c := &cutSeat{fakeMenu: fm, cut: true, comesBack: comesBack}
	prof := Freebuff()
	prof.TmuxSession = ownerSession
	return c, putOnModel(context.Background(), c, prof, runner.Request{Family: "deepseek"})
}

func TestASeatThatHidesItsModelDrawsItsScreenAgain(t *testing.T) {
	c, err := claimsCut(t, true)
	if err != nil {
		t.Fatal(err)
	}
	if c.redrawn != 1 || !strings.Contains(c.Banner(), "DeepSeek V4.1 Flash Efficient") {
		t.Errorf("the seat was drawn again %d times and runs %q", c.redrawn, c.Banner())
	}
}

// The fast model costs an account three times as much, so a job never starts on a model that nobody can read.
func TestASeatWhoseModelCannotBeReadGetsNoJob(t *testing.T) {
	if _, err := claimsCut(t, false); err == nil {
		t.Error("the seat was given a job on an unknown model")
	}
}
