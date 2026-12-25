package seat

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// choiceSeat is a terminal whose program has too few hours left for its model. Like Freebuff it keeps the message it
// did not send, opens the model menu on Enter, and ends when the clearing key is pressed twice at an empty prompt.
type choiceSeat struct {
	*mux.Fake
	mu      sync.Mutex
	shows   string // "", "box" or "menu"
	message string
	chosen  bool
	keys    []string
}

func (c *choiceSeat) SendText(_ context.Context, _, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.message += text
	return nil
}

func (c *choiceSeat) SendKeys(_ context.Context, _ string, keys ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, key := range keys {
		c.keys = append(c.keys, key)
		c.press(key)
	}
	return nil
}

func (c *choiceSeat) press(key string) {
	switch {
	case key == "Enter" && c.shows == "box":
		c.shows = "menu"
	case key == "Enter" && c.shows == "menu":
		c.shows, c.chosen = "", true
	case key == "Enter" && c.message != "":
		c.shows = "box"
	case key == "Escape":
		c.shows = ""
	case key == keyClearMessage:
		c.message = ""
	}
}

func (c *choiceSeat) Capture(context.Context, string, int) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.shows == "box":
		return "│ Not enough hours for Fake Model Fast: an hour on it takes 3 hours. │\n│ Enter: choose another model  Esc: back to draft │", nil
	case c.shows == "menu":
		return "↑↓ choose model · Enter select · Esc cancel\n│ › Other Model │", nil
	case c.message != "":
		return "│ " + c.message + " │", nil
	}
	return "│ Enter a coding task or / for commands │", nil
}

func newChoiceSeat(t *testing.T) (*Adapter, *choiceSeat) {
	t.Helper()
	a, fm, queue := queueSeat(t, "deaf")
	c := &choiceSeat{Fake: fm}
	a.Mux = func(context.Context) (mux.Multiplexer, error) { return c, nil }
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(50 * time.Millisecond),
			ScreenTexts: map[ScreenState][]string{ScreenStateIdle: {"Enter a coding task"}}}}
	}
	return a, c
}

// checkLeftAsFound checks that the seat is ready for its next task: no model was chosen, and the message is gone.
func checkLeftAsFound(t *testing.T, c *choiceSeat) {
	t.Helper()
	if c.chosen {
		t.Errorf("another model was chosen (keys %q)", c.keys)
	}
	if c.shows != "" || c.message != "" {
		t.Errorf("the seat shows %q with the message %q (keys %q)", c.shows, c.message, c.keys)
	}
	if n := strings.Count(strings.Join(c.keys, " "), keyClearMessage); n > 1 {
		t.Errorf("the key that clears the message was pressed %d times", n)
	}
}

func TestASeatWithTooFewHoursGivesTheTaskBack(t *testing.T) {
	a, c := newChoiceSeat(t)
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	_, err := a.Run(ctx, queueReq(t, "worker"))
	var failed *runner.Error
	if !errors.As(err, &failed) || failed.Class != runner.ErrUsageTapped || !strings.Contains(failed.Msg, "Not enough hours for Fake Model Fast") {
		t.Fatalf("the account's message did not come through: %v", err)
	}
	checkLeftAsFound(t, c)
}

// A seat that shows its model menu does not work, however it got there.
func TestASeatWithItsModelMenuOpenGivesTheTaskBack(t *testing.T) {
	a, c := newChoiceSeat(t)
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	req := queueReq(t, "worker")
	c.shows = "menu"
	st := queueState{Marker: "cw-1", Session: ownerSession, Profile: "q", Nudges: 1, Engaged: true, Result: req.StageDir + "/queue/RESULT.json"}
	if err := writeQueueState(req.StageDir, st); err != nil {
		t.Fatal(err)
	}
	_, err := a.Run(ctx, req)
	if !errors.Is(err, ErrGaveUp) {
		t.Fatalf("the task was not given back: %v", err)
	}
	checkLeftAsFound(t, c)
}

// The words count only at the bottom of the screen, where the program shows its boxes.
func TestUsedUpWordsInTheChatMeanNothing(t *testing.T) {
	screen := "the log says: Not enough hours for Fake Model\n" + strings.Repeat("a line of work\n", 14)
	if said := usedUpText(Freebuff(), screen); said != "" {
		t.Errorf("read %q as the account's own message", said)
	}
}
