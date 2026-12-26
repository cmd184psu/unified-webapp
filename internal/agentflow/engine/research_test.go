package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The tool of the tests knows one address of any program.
const showOneAddress = `for a in $ADDRESSES; do echo "=== $a"; if [ "$a" = 0x10 ]; then echo "int price() in $(cat "$FILE")"; fi; done`

const priceNote = `# Prices

- [confirmed] The price doubles above level 3. {demo:0x10}
- [confirmed] Level 0 is free. {rules.txt:2}
`

// newResearchRun is an effort with one question. Its project has a check that always fails, which must not
// matter to a note.
func newResearchRun(t *testing.T) (*chainRun, string) {
	t.Helper()
	folder := folderToRead(t)
	return newResearchRunReading(t, folder, []string{folder}), folder
}

func folderToRead(t *testing.T) string {
	t.Helper()
	folder := t.TempDir()
	writeFile(t, filepath.Join(folder, "demo"), "the program")
	writeFile(t, filepath.Join(folder, "rules.txt"), "levels\nlevel 0 costs nothing\nlevel 4 costs double\n")
	return folder
}

// newResearchRunReading is newResearchRun with the folders that the task itself lists.
func newResearchRunReading(t *testing.T, folder string, listed []string) *chainRun {
	t.Helper()
	c := newChainRun(t, nil, []model.TaskDef{{Key: "Q1", Phase: "P", Title: "How are prices worked out?", Prompt: "Look at price().",
		Acceptance: []string{"R1 is answered"}, FilesTouched: []string{"notes/prices.md"}, Kind: model.KindResearch, Read: listed}})
	p, err := c.st.GetProject(context.Background(), c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.Research = model.ResearchSetup{Read: []string{folder},
		Tools: []model.ResearchTool{{Name: "reader", Use: "Run it with an address.", Show: showOneAddress}}}
	if err := c.st.UpdateProject(context.Background(), "t", p); err != nil {
		t.Fatal(err)
	}
	return c
}

// A plan can be made before the project names its folders. The task then lists none, and nothing that its worker wrote
// could ever be found.
func TestAQuestionThatListsNoFolderReadsTheProjectsFolders(t *testing.T) {
	folder := folderToRead(t)
	c := newResearchRunReading(t, folder, nil)
	c.fake.Script("worker", writeNote(priceNote))
	c.fake.Script("reviewer", reviewOf(`{"line":3,"mark":"confirmed","why":"yes"},{"line":4,"mark":"confirmed","why":"yes"}`))
	c.run()
	c.waitComplete()
	if told := c.fake.CallsFor("worker")[0].Prompt; !strings.Contains(told, folder) {
		t.Errorf("the worker is not told about %q", folder)
	}
}

// writeNote is a worker that writes the note.
func writeNote(note string) runner.Step {
	return runner.Step{Reply: `{"summary":"looked it up","files_changed":["notes/prices.md"],"learnings":[]}`, Edit: noteWriter(note).write}
}

type noteWriter string

func (n noteWriter) write(r runner.Request) error {
	file := filepath.Join(r.Workdir, "notes", "prices.md")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(n), 0o644)
}

func (c *chainRun) mergedNote() string {
	c.t.Helper()
	ef, err := c.st.GetEffort(context.Background(), c.effort)
	if err != nil {
		c.t.Fatal(err)
	}
	return gitT(c.t, c.repo, "show", ef.IntegrationBranch+":notes/prices.md")
}

func reviewOf(claims string) runner.Step {
	return runner.Step{Reply: `{"verdict":"pass","summary":"read","issues":[],"repair_prompt":"","claims":[` + claims + `]}`}
}

// A question goes from the worker's note to the merge. The reviewer sees what stands at each place, and a
// claim it still does not believe after the note was corrected is marked down.
func TestAQuestionEndsInANoteWithHonestMarks(t *testing.T) {
	c, folder := newResearchRun(t)
	c.fake.Script("worker", writeNote(priceNote))
	c.fake.Script("reviewer", reviewOf(`{"line":3,"mark":"partial","why":"Only the first branch is shown."},{"line":4,"mark":"confirmed","why":"It says so."}`))
	if err := c.st.UpdateSettings(t.Context(), "t", map[string]string{store.TuneNoteCorrections: "0"}); err != nil {
		t.Fatal(err)
	}
	c.run()
	c.waitComplete()

	note := c.mergedNote()
	if !strings.Contains(note, "- [partial] The price doubles above level 3. {demo:0x10}\n  - Review: Only the first branch is shown.") {
		t.Errorf("the claim was not marked down:\n%s", note)
	}
	if !strings.Contains(note, "- [confirmed] Level 0 is free. {rules.txt:2}") {
		t.Errorf("a claim that holds was changed:\n%s", note)
	}
	asked := c.fake.CallsFor("reviewer")[0].Prompt
	for _, want := range []string{"int price() in the program", "2  level 0 costs nothing", `"claims"`} {
		if !strings.Contains(asked, want) {
			t.Errorf("the reviewer does not see %q", want)
		}
	}
	told := c.fake.CallsFor("worker")[0].Prompt
	for _, want := range []string{folder, "Run it with an address.", "[not found]", "Look at price()."} {
		if !strings.Contains(told, want) {
			t.Errorf("the worker is not told %q", want)
		}
	}
	for _, not := range []string{"{{", "Definition of done", "Never search or read outside it"} {
		if strings.Contains(told, not) {
			t.Errorf("the worker is told %q", not)
		}
	}
}

// The reviewer also sees what the notes beside this one say about the same source, so that two notes do not
// contradict each other.
func TestTheReviewerSeesWhatOtherNotesSayAboutTheSource(t *testing.T) {
	c, _ := newResearchRun(t)
	if err := os.Mkdir(filepath.Join(c.repo, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(c.repo, "notes", "fees.md"), "# Fees\n\nAn introduction.\n\n- [CONFIRMED] The price triples above level 3. {/somewhere/demo:0x20}\n")
	writeFile(t, filepath.Join(c.repo, "notes", "weather.md"), "- [confirmed] It rains on Sundays. {weather.txt:1}\n")
	gitT(t, c.repo, "add", "notes")
	gitT(t, c.repo, "commit", "-q", "-m", "two notes")
	c.fake.Script("worker", writeNote(priceNote))
	c.fake.Script("reviewer", reviewOf(`{"line":3,"mark":"confirmed","why":"Yes."},{"line":4,"mark":"confirmed","why":"Yes."}`))
	c.run()
	c.waitComplete()
	asked := c.fake.CallsFor("reviewer")[0].Prompt
	_, others, _ := strings.Cut(asked, "## Other notes")
	if !strings.Contains(others, "### fees.md") || !strings.Contains(others, "- [confirmed] The price triples above level 3.") {
		t.Errorf("the reviewer does not see the other note: %q", others)
	}
	for _, not := range []string{"rains", "An introduction", "doubles"} {
		if strings.Contains(others, not) {
			t.Errorf("the reviewer gets %q, which does not help", not)
		}
	}
}

// A place that does not exist goes back to the worker, before any reviewer reads the note.
func TestAPlaceThatDoesNotExistGoesBackToTheWorker(t *testing.T) {
	c, _ := newResearchRun(t)
	c.fake.Script("worker", writeNote("- [confirmed] It doubles. {demo:0x99}\n- [guess] Free. {rules.txt:70}\n"), writeNote(priceNote))
	c.fake.Script("reviewer", reviewOf(`{"line":3,"mark":"confirmed","why":"Yes."},{"line":4,"mark":"confirmed","why":"Yes."}`))
	c.run()
	c.waitComplete()
	calls := c.fake.CallsFor("worker")
	if len(calls) != 2 || len(c.fake.CallsFor("reviewer")) != 1 {
		t.Fatalf("%d workers and %d reviewers, want 2 and 1", len(calls), len(c.fake.CallsFor("reviewer")))
	}
	for _, want := range []string{"line 1: ", "0x99", "line 2: ", "3 lines"} {
		if !strings.Contains(calls[1].Prompt, want) {
			t.Errorf("the second try is not told %q", want)
		}
	}
}

// A seat's session can end after an hour of reading. What stands in the note by then is kept for the next writer.
func TestTheNextWriterGoesOnFromAHalfWrittenNote(t *testing.T) {
	c, _ := newResearchRun(t)
	cutOff := writeNote("- [confirmed] Level 0 is free. {rules.txt:2}\n")
	cutOff.Reply, cutOff.ErrClass = "", runner.ErrCrash
	c.fake.Script("worker", cutOff, runner.Step{Reply: writeNote("").Reply, Edit: goOn})
	c.fake.Script("reviewer", reviewOf(`{"line":1,"mark":"confirmed","why":"Yes."},{"line":2,"mark":"confirmed","why":"Yes."}`))
	c.run()
	c.waitComplete()
	if !strings.Contains(c.mergedNote(), "Level 0 is free") || !strings.Contains(c.mergedNote(), "Level 4 costs double") {
		t.Errorf("the note does not hold both parts: %s", c.mergedNote())
	}
	if !strings.Contains(c.fake.CallsFor("worker")[0].Prompt, "as soon as you have it") {
		t.Error("the writer is not told to write down what it finds as it goes")
	}
}

// goOn adds a claim to the note that is there.
func goOn(r runner.Request) error {
	note, err := os.ReadFile(filepath.Join(r.Workdir, "notes", "prices.md"))
	if err != nil {
		return err
	}
	return noteWriter(string(note) + "- [confirmed] Level 4 costs double. {rules.txt:3}\n").write(r)
}

// Files that the project links into every copy are its own, so a note may quote them.
func TestANoteMayQuoteALinkedFile(t *testing.T) {
	c, _ := newResearchRun(t)
	texts := t.TempDir()
	writeFile(t, filepath.Join(texts, "story.txt"), "once\nlevel 0 is free\n")
	if err := os.Symlink(texts, filepath.Join(c.repo, "texts")); err != nil {
		t.Fatal(err)
	}
	p, err := c.st.GetProject(context.Background(), c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.LocalFiles = []string{"texts"}
	if err := c.st.UpdateProject(context.Background(), "t", p); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", writeNote("- [confirmed] Level 0 is free. {texts/story.txt:2}\n"))
	c.fake.Script("reviewer", reviewOf(`{"line":1,"mark":"confirmed","why":"It says so."}`))
	c.run()
	c.waitComplete()
	if n := len(c.fake.CallsFor("worker")); n != 1 {
		t.Errorf("the note was sent back %d times: %s", n-1, c.fake.CallsFor("worker")[n-1].Prompt)
	}
}

// A note without a single address is checked like any other, although no tool runs for it.
func TestANoteWithoutAddressesIsChecked(t *testing.T) {
	c, _ := newResearchRun(t)
	c.fake.Script("worker", writeNote("- [confirmed] Level 0 is free. Seen in rules.txt.\n"), writeNote("- [confirmed] Level 0 is free. {rules.txt:2}\n"))
	c.fake.Script("reviewer", reviewOf(`{"line":1,"mark":"confirmed","why":"It says so."}`))
	c.run()
	c.waitComplete()
	calls := c.fake.CallsFor("worker")
	if len(calls) != 2 {
		t.Fatalf("%d workers, want 2", len(calls))
	}
	if !strings.Contains(calls[1].Prompt, "does not say where it was read") {
		t.Error("the second try is not told what was wrong with the note")
	}
}

// showLongAnswers answers for every address with more text than AF keeps of one command, all answers together.
const showLongAnswers = `for a in $ADDRESSES; do echo "=== $a"; echo "int part_$a()"; yes "a long line of the program, over and over" | head -n 2500; done`

// A tool may say more about all addresses together than AF keeps of one command. No address is lost by that.
func TestALongAnswerLosesNoAddress(t *testing.T) {
	c, _ := newResearchRun(t)
	p, err := c.st.GetProject(context.Background(), c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.Research.Tools[0].Show = showLongAnswers
	if err := c.st.UpdateProject(context.Background(), "t", p); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", writeNote("- [confirmed] Six parts. {demo:0x1} {demo:0x2} {demo:0x3} {demo:0x4} {demo:0x5} {demo:0x6}\n"))
	c.fake.Script("reviewer", reviewOf(`{"line":1,"mark":"confirmed","why":"All six are there."}`))
	c.run()
	c.waitComplete()
	if workers := len(c.fake.CallsFor("worker")); workers != 1 {
		t.Fatalf("%d workers, want 1: an address got lost", workers)
	}
	asked := c.fake.CallsFor("reviewer")[0].Prompt
	for _, part := range []string{"int part_0x1()", "int part_0x3()", "int part_0x4()", "int part_0x6()"} {
		if !strings.Contains(asked, part) {
			t.Errorf("the reviewer does not see %q", part)
		}
	}
}

// A note with a claim the reviewer doubts goes back to its writer once, with the reason, so that the note itself gets
// better and holds no remarks about itself.
func TestADoubtedClaimIsCorrectedByItsWriter(t *testing.T) {
	c, _ := newResearchRun(t)
	better := strings.Replace(priceNote, "[confirmed] The price doubles above level 3.", "[partial] The price doubles above level 3; other levels are open.", 1)
	c.fake.Script("worker", writeNote(priceNote), writeNote(better))
	doubt := reviewOf(`{"line":3,"mark":"partial","why":"Only the first branch is shown."},{"line":4,"mark":"confirmed","why":"It says so."}`)
	c.fake.Script("reviewer", doubt, doubt)
	c.run()
	c.waitComplete()
	if note := c.mergedNote(); note != strings.TrimSpace(better) {
		t.Errorf("note:\n%s", note)
	}
	told := c.fake.CallsFor("worker")
	if len(told) != 2 {
		t.Fatalf("%d workers were asked", len(told))
	}
	for _, want := range []string{"The price doubles above level 3.", "partial: Only the first branch is shown."} {
		if !strings.Contains(told[1].Prompt, want) {
			t.Errorf("the writer is not told %q", want)
		}
	}
	if _, doubts, _ := strings.Cut(told[1].Prompt, doubtedHeading); strings.Contains(doubts, "- [confirmed] Level 0 is free.\n  ") {
		t.Error("the writer is asked to correct a claim that holds")
	}
}

// A claim the reviewer passes over is not left as confirmed.
func TestAClaimNobodyJudgedIsNotConfirmed(t *testing.T) {
	c, _ := newResearchRun(t)
	c.fake.Script("worker", writeNote(priceNote))
	c.fake.Script("reviewer", reviewOf(`{"line":3,"mark":"confirmed","why":"Yes."}`))
	c.run()
	c.waitComplete()
	if note := c.mergedNote(); !strings.Contains(note, "- [partial] Level 0 is free.") || !strings.Contains(note, "- [confirmed] The price doubles") {
		t.Errorf("note:\n%s", note)
	}
}

// The project's checks are about code. They do not hold up a note.
func TestANoteIsNotHeldUpByTheProjectsChecks(t *testing.T) {
	c, _ := newResearchRun(t)
	p, err := c.st.GetProject(context.Background(), c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.FeedbackCmds = []string{"sh check.sh"}
	if err := c.st.UpdateProject(context.Background(), "t", p); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", writeNote(priceNote))
	c.fake.Script("reviewer", reviewOf(`{"line":3,"mark":"confirmed","why":"Yes."},{"line":4,"mark":"confirmed","why":"Yes."}`))
	c.run()
	c.waitComplete()
	stages, err := c.st.ListAttemptStages(context.Background(), c.attempts(0)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range stages {
		if st.Role == "verify" && strings.Contains(string(st.Parsed), "check.sh") {
			t.Errorf("the note was checked like code: %s", st.Parsed)
		}
	}
}

func TestANoteThatRepeatsTheProgramIsSentBack(t *testing.T) {
	problems := copyProblems("```\nint a;\nint b;\nint c;\n```\n- [guess] So. {demo:0x10}\n", []string{"int a;\n  int b;\n  int c;\n"})
	if len(problems) != 1 || !strings.Contains(problems[0], "line 2") {
		t.Errorf("problems = %q", problems)
	}
}

// The final check learns which requirements a note answers. A question it finds unanswered is asked again: its
// task is research once more, on the same note.
func TestAnOpenQuestionIsAskedAgain(t *testing.T) {
	c, folder := newResearchRun(t)
	c.frd()
	c.acceptanceRounds("2")
	judged := `{"line":3,"mark":"confirmed","why":"Yes."},{"line":4,"mark":"confirmed","why":"Yes."}`
	c.fake.Script("worker", writeNote(priceNote), writeNote(priceNote+"- [guess] Members pay less. {rules.txt:3}\n"))
	c.fake.Script("reviewer", reviewOf(judged),
		runner.Step{Reply: `{"verdict":"gaps","summary":"one open question","gaps":[{"requirement":"R1","evidence":"no claim about members","problem":"what members pay is not answered","fix":"find out what members pay","files":["notes/prices.md"]}]}`},
		reviewOf(judged+`,{"line":5,"mark":"guess","why":"Nothing says so."}`), runner.Step{Reply: acceptOK})
	c.run()
	c.waitComplete()

	if note := c.mergedNote(); !strings.Contains(note, "- [guess] Members pay less.") {
		t.Errorf("note:\n%s", note)
	}
	check := c.fake.CallsFor("reviewer")[1].Prompt
	for _, want := range []string{"- notes/prices.md: How are prices worked out?", "are answers, not gaps"} {
		if !strings.Contains(check, want) {
			t.Errorf("the final check is not told %q", want)
		}
	}
	again := c.fake.CallsFor("worker")[1].Prompt
	for _, want := range []string{"You answer one question", folder, "what members pay", "already there"} {
		if !strings.Contains(again, want) {
			t.Errorf("the second worker is not told %q", want)
		}
	}
}

// The merged note names what was read without the folders of this computer.
func TestAMergedNoteNamesNoFoldersOfThisComputer(t *testing.T) {
	c, folder := newResearchRun(t)
	long := strings.ReplaceAll(priceNote, "{rules.txt:2}", "{"+folder+"/rules.txt:2}")
	c.fake.Script("worker", writeNote(long))
	c.fake.Script("reviewer", reviewOf(`{"line":3,"mark":"confirmed","why":"yes"},{"line":4,"mark":"confirmed","why":"yes"}`))
	c.run()
	c.waitComplete()
	if note := c.mergedNote(); strings.Contains(note, folder) || !strings.Contains(note, "{rules.txt:2}") {
		t.Errorf("the note:\n%s", note)
	}
}
