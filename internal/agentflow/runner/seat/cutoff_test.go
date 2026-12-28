package seat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// saveChat saves a chat of a seat as Freebuff does.
func saveChat(t *testing.T, homes, home, session, when, text string) {
	t.Helper()
	folder := filepath.Join(homes, home, ".config", "manicode", "projects", session, "chats", when)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "chat-messages.json"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A seat whose session ends in the middle of a job leaves what it wrote in its chat of this job, and only that.
func TestACutOffSeatLeavesItsNotes(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct{ blocks, want string }{
		"it wrote what it thought": {`{"type":"tool","toolName":"read_files"},{"type":"text","textType":"reasoning","content":"ParseArgv keeps the quotes."},{"type":"text","content":"Next: the test."}`, "ParseArgv keeps the quotes.\n\nNext: the test."},
		"it only used tools":       {`{"type":"tool","toolName":"read_files"}`, wroteNoNotes},
		"it did not begin":         {``, ""},
	} {
		t.Run(name, func(t *testing.T) {
			a, _, _ := limitQueueSeat(t, "│ "+limitEndedText+" │\n", now)
			homes := t.TempDir()
			a.HomesRoot = func(context.Context) string { return homes }
			req := queueReq(t, "worker")
			_, prof, err := a.profileForReq(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			adoptQueueStage(t, req, 1)
			home := a.seatHome(t.Context(), req, prof)
			saveChat(t, homes, home, prof.TmuxSession, "2026-12-28T11-00", `[{"variant":"user","content":"do this task: `+req.StageDir+`/queue/TASK-1.md"},{"variant":"ai","content":"","blocks":[`+c.blocks+`]}]`)
			saveChat(t, homes, home, prof.TmuxSession, "2026-12-28T11-30", `[{"variant":"user","content":"another task"},{"variant":"ai","blocks":[{"type":"text","content":"of another job"}]}]`)
			if _, err := a.Run(context.Background(), req); err == nil {
				t.Fatal("the seat was not cut off")
			}
			if got := runner.CutOffNotes(req.StageDir); got != c.want {
				t.Errorf("notes = %q, want %q", got, c.want)
			}
		})
	}
}

func TestTheNotesOfALongChatAreItsLastOnes(t *testing.T) {
	blocks := strings.Repeat(`{"type":"text","content":"`+strings.Repeat("ä", 500)+`"},`, 30) + `{"type":"text","content":"the last one"}`
	got := lastNotes([]byte(`[{"variant":"ai","blocks":[` + blocks + `]}]`))
	if len(got) > maxNotes+100 || !strings.HasSuffix(got, "\n\nthe last one") {
		t.Errorf("%d bytes that end in %q", len(got), got[max(0, len(got)-40):])
	}
	if short := shorten("ää", 3); short != "ä …" {
		t.Errorf("cut to %q", short)
	}
}
