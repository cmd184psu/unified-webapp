package seat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

var nextFile = regexp.MustCompile("`(/[^`]*-part[0-9]+\\.md)`")

// longPrompt is a numbered text of at least size bytes.
func longPrompt(size int) string {
	var b strings.Builder
	for n := 1; b.Len() < size; n++ {
		fmt.Fprintf(&b, "Rule %d: this line says what the program has to do in case %d.\n", n, n)
	}
	return b.String()
}

// handedOver starts a job with this prompt on a seat that never answers and returns the files that it was given, in
// the order in which one names the next.
func handedOver(t *testing.T, prompt string) (runner.Request, []string) {
	t.Helper()
	a, _, _ := queueSeat(t, "deaf")
	req := queueReq(t, "reviewer")
	if err := os.WriteFile(req.PromptPath, []byte(prompt), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the task file", taskIsWritten(req))
	st, _ := readQueueState(req.StageDir)
	files := []string{readFile(t, st.TaskFile)}
	for next := nextFile.FindStringSubmatch(files[0]); next != nil; next = nextFile.FindStringSubmatch(files[len(files)-1]) {
		files = append(files, readFile(t, next[1]))
	}
	cancel()
	get(t, ch)
	return req, files
}

func taskIsWritten(req runner.Request) func() bool {
	return func() bool {
		st, ok := readQueueState(req.StageDir)
		return ok && st.TaskFile != ""
	}
}

// A seat's file reader cuts a long file off. A long task therefore comes in several files, and each names the next.
func TestALongTaskComesInSeveralFiles(t *testing.T) {
	prompt := longPrompt(100 << 10)
	req, files := handedOver(t, prompt)
	if len(files) != 3 {
		t.Fatalf("the task came in %d files, want 3", len(files))
	}
	word := checkWord(promptRound(req))
	for i, text := range files {
		if len(text) > seatFileSize {
			t.Errorf("file %d holds %d bytes, more than a seat reads in one go", i+1, len(text))
		}
		if !strings.Contains(text, fmt.Sprintf("file %d of 3", i+1)) {
			t.Errorf("file %d does not say which one it is", i+1)
		}
		if strings.Contains(text, word) != (i == 2) {
			t.Errorf("file %d: the check word belongs at the end of the last file only", i+1)
		}
	}
	all := strings.Join(files, "")
	at := 0
	for _, line := range strings.SplitAfter(prompt, "\n") {
		found := strings.Index(all[at:], line)
		if found < 0 {
			t.Fatalf("a line is missing, is cut or stands in the wrong place: %q", line)
		}
		at += found
	}
}

func TestAShortTaskStaysInOneFile(t *testing.T) {
	req, files := handedOver(t, longPrompt(20<<10))
	if len(files) != 1 || strings.Contains(files[0], "file 1 of") {
		t.Fatalf("a short task came in %d files", len(files))
	}
	st, _ := readQueueState(req.StageDir)
	if strings.Contains(st.TaskFile, st.Marker) {
		t.Errorf("the file's name gives the check word away: %s", st.TaskFile)
	}
	if more, _ := filepath.Glob(filepath.Join(req.StageDir, queueDirName, "*-part*")); len(more) != 0 {
		t.Fatalf("files nobody needs: %v", more)
	}
}

// One line can be longer than a file. It is cut between two characters, never inside one.
func TestALineLongerThanAFileIsCut(t *testing.T) {
	line := strings.Repeat("ä", seatFileSize)
	texts := cutAtLines("first\n"+line+"\nlast\n", partTextSize)
	if got := strings.Join(texts, ""); got != "first\n"+line+"\nlast\n" {
		t.Fatal("the pieces are not the text")
	}
	for i, text := range texts {
		if len(text) > partTextSize || strings.ToValidUTF8(text, "?") != text {
			t.Errorf("piece %d holds %d bytes or half a character", i+1, len(text))
		}
	}
}

// A seat that forgot the check word is sent to the file that has it.
func TestTheReminderForTheCheckWordNamesTheLastFile(t *testing.T) {
	a, fm, _ := queueSeat(t, "deaf")
	req := queueReq(t, "worker")
	first := filepath.Join(t.TempDir(), "TASK-abc.md")
	if err := writeTaskFiles(first, longPrompt(100<<10)); err != nil {
		t.Fatal(err)
	}
	a.awaitCheckWord(context.Background(), fm, req, &queueState{Session: ownerSession, TaskFile: first}, Profile{})
	typed := strings.Join(fm.TypedInto(ownerSession), "|")
	if !strings.Contains(typed, "last line of "+partFile(first, 2)+",") {
		t.Errorf("the seat is not sent to the last file: %q", typed)
	}
}

// Over the owner's limit a task goes to a model that can take it, and nothing is typed into the seat.
func TestATaskOverTheLimitIsRefused(t *testing.T) {
	a, fm, _ := queueSeat(t, "react")
	req := queueReq(t, "reviewer")
	if err := os.WriteFile(req.PromptPath, []byte(longPrompt(a.longestTask(context.Background())+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := a.Run(context.Background(), req)
	var refused *runner.Error
	if !errors.As(err, &refused) || refused.Class != runner.ErrContext {
		t.Fatalf("err = %v, want %s", err, runner.ErrContext)
	}
	if typed := fm.TypedInto(ownerSession); len(typed) != 0 {
		t.Fatalf("typed into the seat: %q", typed)
	}
}
