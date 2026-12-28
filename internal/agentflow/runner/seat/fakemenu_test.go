package seat

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

func TestFakeMenuBehavesLikeFreebuff(t *testing.T) {
	ctx := context.Background()
	entries := fakeMenuEntries()
	if len(entries) != 14 {
		t.Fatalf("fake menu has %d entries, want 14", len(entries))
	}

	// Default lag is 2: a key shows on Capture only after two Capture calls.
	fm := newFakeMenu()
	_ = fm.Create(ctx, muxSpec("s"))
	_ = fm.SendText(ctx, "s", "/model")
	_ = fm.SendKeys(ctx, "s", "Enter")
	first, _ := fm.Capture(ctx, "s", 0)
	second, _ := fm.Capture(ctx, "s", 0)
	if strings.Contains(first, "›") {
		t.Fatalf("menu opened on the first Capture with the default lag: %q", first)
	}
	if !strings.Contains(second, "›") || !strings.Contains(second, entries[0]) {
		t.Fatalf("menu did not show %q highlighted after the lag:\n%s", entries[0], second)
	}
	if got := fm.Highlighted(); got != entries[0] {
		t.Fatalf("highlighted %q, want %q", got, entries[0])
	}

	// A key shows only after the configured lag: use lag 1 for wrap frames.
	fm = newFakeMenu(withMenuLag(1))
	_ = fm.SendText(ctx, "s", "/model")
	_ = fm.SendKeys(ctx, "s", "Enter")
	_, _ = fm.Capture(ctx, "s", 0)
	if !fm.MenuOpen() || fm.Highlighted() != entries[0] {
		t.Fatalf("menu should open on entry %q, got open=%v highlighted=%q", entries[0], fm.MenuOpen(), fm.Highlighted())
	}

	// Up from the first entry wraps to the last and shows one frame with no highlighted entry.
	_ = fm.SendKeys(ctx, "s", "Up")
	blank, _ := fm.Capture(ctx, "s", 0)
	if strings.Contains(blank, "›") {
		t.Fatalf("wrap frame still has a highlighted entry:\n%s", blank)
	}
	if fm.Highlighted() != "" {
		t.Fatalf("wrap frame highlighted %q, want none", fm.Highlighted())
	}
	wrapped, _ := fm.Capture(ctx, "s", 0)
	if fm.Highlighted() != entries[13] {
		t.Fatalf("Up from first highlighted %q, want %q", fm.Highlighted(), entries[13])
	}
	if !strings.Contains(wrapped, "›") || !strings.Contains(wrapped, entries[13]) {
		t.Fatalf("menu did not show %q highlighted after wrap:\n%s", entries[13], wrapped)
	}

	// Down from the last entry wraps to the first.
	_ = fm.SendKeys(ctx, "s", "Down")
	_, _ = fm.Capture(ctx, "s", 0) // blank wrap frame
	_, _ = fm.Capture(ctx, "s", 0)
	if fm.Highlighted() != entries[0] {
		t.Fatalf("Down from last highlighted %q, want %q", fm.Highlighted(), entries[0])
	}

	// Enter closes the menu and sets the bottom banner, wrapped at 80 columns, naming the entry.
	_ = fm.SendKeys(ctx, "s", "Down")
	_, _ = fm.Capture(ctx, "s", 0) // blank wrap frame
	_ = fm.SendKeys(ctx, "s", "Enter")
	_, _ = fm.Capture(ctx, "s", 0)
	if fm.MenuOpen() {
		t.Fatal("Enter should close the menu")
	}
	banner := fm.Banner()
	if banner == "" || !strings.Contains(banner, entries[1]) {
		t.Fatalf("banner %q does not name entry %q", banner, entries[1])
	}
	// Check the banner wrapping on screen.
	screen, _ := fm.Capture(ctx, "s", 0)
	if !strings.Contains(screen, "DeepSeek V4.1 Flash") {
		t.Fatalf("banner screen does not name the entry:\n%s", screen)
	}
	var bannerLines []string
	for _, l := range strings.Split(screen, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if len(l) > 80 {
			t.Fatalf("banner line longer than 80 columns (%d): %q", len(l), l)
		}
		bannerLines = append(bannerLines, l)
	}
	if len(bannerLines) < 2 {
		t.Fatalf("long banner should wrap onto more than one line:\n%s", screen)
	}

	// Escape closes the menu and leaves the banner unchanged.
	before := fm.Banner()
	_ = fm.SendText(ctx, "s", "/model")
	_ = fm.SendKeys(ctx, "s", "Enter")
	for i := 0; i < 4; i++ {
		_, _ = fm.Capture(ctx, "s", 0)
	}
	if !fm.MenuOpen() {
		t.Fatal("menu should reopen on /model and Enter")
	}
	_ = fm.SendKeys(ctx, "s", "Down")
	_ = fm.SendKeys(ctx, "s", "Escape")
	for i := 0; i < 4; i++ {
		_, _ = fm.Capture(ctx, "s", 0)
	}
	if fm.MenuOpen() {
		t.Fatal("Escape should close the menu")
	}
	if fm.Banner() != before {
		t.Fatalf("Escape changed the banner: %q -> %q", before, fm.Banner())
	}

	// Every input is recorded in order.
	want := []string{"/model", "<Enter>", "<Up>", "<Down>", "<Down>", "<Enter>", "/model", "<Enter>", "<Down>", "<Escape>"}
	if got := fm.Inputs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("recorded inputs %v, want %v", got, want)
	}
}

func TestFakeMenuOptions(t *testing.T) {
	ctx := context.Background()
	entries := fakeMenuEntries()

	// Ignore /model: the seat does not answer.
	ignored := newFakeMenu(withMenuIgnoreModel())
	_ = ignored.SendText(ctx, "s", "/model")
	_ = ignored.SendKeys(ctx, "s", "Enter")
	for i := 0; i < 4; i++ {
		_, _ = ignored.Capture(ctx, "s", 0)
	}
	if ignored.MenuOpen() {
		t.Fatal("ignored /model should not open the menu")
	}

	// Drop a key press: a wrong entry gets picked.
	dropped := newFakeMenu(withMenuLag(1), withMenuDropKey(2)) // 1=/model Enter, 2=Down, 3=Enter
	_ = dropped.SendText(ctx, "s", "/model")
	_ = dropped.SendKeys(ctx, "s", "Enter")
	_, _ = dropped.Capture(ctx, "s", 0)
	_ = dropped.SendKeys(ctx, "s", "Down")
	_ = dropped.SendKeys(ctx, "s", "Enter")
	for i := 0; i < 4; i++ {
		_, _ = dropped.Capture(ctx, "s", 0)
	}
	if dropped.MenuOpen() {
		t.Fatal("Enter should close the menu")
	}
	if dropped.Banner() == "" || !strings.Contains(dropped.Banner(), entries[0]) {
		t.Fatalf("dropped Down should pick %q, got banner %q", entries[0], dropped.Banner())
	}
	if got := dropped.Inputs(); len(got) != 4 {
		t.Fatalf("dropped key should still be recorded: %v", got)
	}

	// Omit an entry.
	omitted := newFakeMenu(withMenuOmitEntry("Beam 1.0"))
	if got := omitted.Entries(); len(got) != 13 {
		t.Fatalf("omitted menu has %d entries, want 13", len(got))
	}
	for _, e := range omitted.Entries() {
		if strings.Contains(e, "Beam 1.0") {
			t.Fatalf("omitted entry still present: %q", e)
		}
	}

	// Show a halt text.
	halted := newFakeMenu(withMenuHaltText("in use elsewhere"))
	screen, _ := halted.Capture(ctx, "s", 0)
	if !strings.Contains(screen, "in use elsewhere") {
		t.Fatalf("halt screen missing halt text:\n%s", screen)
	}
}

// fakeMenuEntries is the Freebuff /model menu circle, in order.
func fakeMenuEntries() []string {
	return []string{
		"DeepSeek V4.1 Flash Fast • Balanced · Fastest · Images",
		"DeepSeek V4.1 Flash • Balanced · Steady speed · Images",
		"GPT-6 Luna • High · Strong all-around · Images",
		"Muse Spark 1.3 • High · Falls back when busy",
		"Claude Haiku 5.5 · 100k context • Balanced · Anthropic · fast · Images",
		"Muse Ember • Balanced · Meta · fast · Images · New",
		"GPT-6.1 Terra • Balanced · OpenAI · 2 sessions a day · Images",
		"DeepSeek V4.1 Flash Efficient · Cheapest · Images · New · Promotional",
		"Beam 1.0 · Reflection · coding · New",
		"Nemotron 3.5 Lightning · Fast",
		"Flint 1.1 · Recursive · coding",
		"Glyph Cluster · Stealth preview",
		"Solar Pro 4 · Upstage flagship · Promotional",
		"Solar Mini 4.5 · Fast and light · Promotional",
	}
}

func muxSpec(name string) mux.Spec { return mux.Spec{Name: name} }

type menuOpt func(*fakeMenu)

// withMenuLag sets how many Capture calls pass before a key's effect shows (default 2).
func withMenuLag(n int) menuOpt {
	return func(f *fakeMenu) {
		if n < 1 {
			n = 1
		}
		f.lag = n
	}
}

// withMenuIgnoreModel makes the fake ignore "/model" then Enter (a seat that does not answer).
func withMenuIgnoreModel() menuOpt {
	return func(f *fakeMenu) { f.ignoreModel = true }
}

// withMenuDropKey drops the n-th key press (1-based, counting every key sent to SendKeys),
// so a later Enter can pick a wrong entry.
func withMenuDropKey(n int) menuOpt {
	return func(f *fakeMenu) { f.dropKey = n }
}

// withMenuOmitEntry removes every entry that contains s.
func withMenuOmitEntry(s string) menuOpt {
	return func(f *fakeMenu) { f.omit = append(f.omit, s) }
}

// withMenuShowFewer makes the menu end in an unmarked "Show fewer" row and stop at both ends
// instead of wrapping, as Freebuff's expanded menu does.
func withMenuShowFewer() menuOpt {
	return func(f *fakeMenu) { f.showFewer = true }
}

// withMenuHaltText shows a halt text on the screen at all times.
func withMenuHaltText(s string) menuOpt {
	return func(f *fakeMenu) { f.haltText = s }
}

// withMenuStartCursor sets the 0-based entry the menu opens on (default 0).
// withMenuChatText puts a line of chat text above the banner on the idle screen.
func withMenuChatText(s string) menuOpt {
	return func(f *fakeMenu) { f.chat = s }
}

func withMenuStartCursor(n int) menuOpt {
	return func(f *fakeMenu) { f.startCursor = n }
}

type menuSnapshot struct {
	open      bool
	cursor    int
	highlight bool
	banner    string
}

// fakeMenu is a test mux.Multiplexer for one session that behaves like the Freebuff /model menu.
type fakeMenu struct {
	name        string
	alive       bool
	created     mux.Spec
	tags        map[string]string
	entries     []string
	omit        []string
	lag         int
	startCursor int
	ignoreModel bool
	dropKey     int
	haltText    string
	showFewer   bool
	chat        string

	// logical state (what keys have done)
	logicalOpen   bool
	logicalCursor int
	logicalBanner string
	line          string

	keyCount int
	inputs   []string
	// displayed state (what Capture shows)
	shown     menuSnapshot
	pending   []menuSnapshot
	countdown int
}

var (
	_ mux.Multiplexer = (*fakeMenu)(nil)
)

func newFakeMenu(opts ...menuOpt) *fakeMenu {
	f := &fakeMenu{name: "s", alive: true, lag: 2, entries: fakeMenuEntries()}
	for _, o := range opts {
		o(f)
	}
	if len(f.omit) > 0 {
		var kept []string
		for _, e := range f.entries {
			skip := false
			for _, o := range f.omit {
				if strings.Contains(e, o) {
					skip = true
					break
				}
			}
			if !skip {
				kept = append(kept, e)
			}
		}
		f.entries = kept
	}
	f.shown = menuSnapshot{banner: f.logicalBanner}
	return f
}

// MenuOpen reports whether the menu is on screen.
func (f *fakeMenu) MenuOpen() bool { return f.shown.open }

// Highlighted returns the highlighted entry on screen, or "".
func (f *fakeMenu) Highlighted() string {
	if !f.shown.open || !f.shown.highlight || f.shown.cursor < 0 || f.shown.cursor >= len(f.entries) {
		return ""
	}
	return f.entries[f.shown.cursor]
}

// Banner returns the current banner text, or "".
func (f *fakeMenu) Banner() string { return f.shown.banner }

// Entries returns the visible entries in order.
func (f *fakeMenu) Entries() []string { return append([]string(nil), f.entries...) }

// Inputs returns every input received, in order: literal text, or "<Key>".
func (f *fakeMenu) Inputs() []string { return append([]string(nil), f.inputs...) }

func (f *fakeMenu) push(s menuSnapshot) {
	if len(f.pending) == 0 {
		f.countdown = f.lag
	}
	f.pending = append(f.pending, s)
}

func (f *fakeMenu) logicalSnapshot(highlight bool) menuSnapshot {
	return menuSnapshot{open: f.logicalOpen, cursor: f.logicalCursor, highlight: highlight, banner: f.logicalBanner}
}

func (f *fakeMenu) Create(_ context.Context, s mux.Spec) error {
	if !mux.Valid(s.Name) {
		return fmt.Errorf("mux: invalid session name %q", s.Name)
	}
	f.name = s.Name
	f.alive = true
	f.created = s
	f.tags = map[string]string{}
	for k, v := range s.Tags {
		f.tags[k] = v
	}
	return nil
}

func (f *fakeMenu) SendText(_ context.Context, name, text string) error {
	if !f.alive || (name != "" && name != f.name) {
		return mux.ErrNoSession
	}
	f.inputs = append(f.inputs, text)
	if !f.logicalOpen {
		f.line += text
	}
	return nil
}

func (f *fakeMenu) SendKeys(_ context.Context, name string, keys ...string) error {
	if !f.alive || (name != "" && name != f.name) {
		return mux.ErrNoSession
	}
	for _, k := range keys {
		f.inputs = append(f.inputs, "<"+k+">")
		f.keyCount++
		if f.dropKey > 0 && f.keyCount == f.dropKey {
			continue
		}
		f.handleKey(k)
	}
	return nil
}

func (f *fakeMenu) handleKey(k string) {
	if !f.logicalOpen {
		switch k {
		case "Enter":
			cmd := strings.TrimSpace(f.line)
			f.line = ""
			if cmd == "/model" && !f.ignoreModel {
				f.logicalOpen = true
				f.logicalCursor = f.startCursor
				if f.logicalCursor < 0 || f.logicalCursor >= len(f.entries) {
					f.logicalCursor = 0
				}
				f.push(f.logicalSnapshot(true))
			}
		}
		return
	}
	n := len(f.entries)
	if f.showFewer && (k == "Down" || k == "Up") {
		// Row n is "Show fewer": it can be reached but carries no marker.
		if k == "Down" && f.logicalCursor < n {
			f.logicalCursor++
		} else if k == "Up" && f.logicalCursor > 0 {
			f.logicalCursor--
		}
		f.push(f.logicalSnapshot(f.logicalCursor < n))
		return
	}
	switch k {
	case "Down":
		if n == 0 {
			return
		}
		if f.logicalCursor == n-1 {
			f.logicalCursor = 0
			f.push(f.logicalSnapshot(false)) // wrap frame: no highlighted entry
			f.push(f.logicalSnapshot(true))
		} else {
			f.logicalCursor++
			f.push(f.logicalSnapshot(true))
		}
	case "Up":
		if n == 0 {
			return
		}
		if f.logicalCursor == 0 {
			f.logicalCursor = n - 1
			f.push(f.logicalSnapshot(false))
			f.push(f.logicalSnapshot(true))
		} else {
			f.logicalCursor--
			f.push(f.logicalSnapshot(true))
		}
	case "Enter":
		if n > 0 && f.logicalCursor >= 0 && f.logicalCursor < n {
			f.logicalBanner = f.entries[f.logicalCursor]
		}
		f.logicalOpen = false
		f.push(f.logicalSnapshot(false))
	case "Escape":
		f.logicalOpen = false
		f.push(f.logicalSnapshot(false))
	}
}

func (f *fakeMenu) Capture(_ context.Context, name string, _ int) (string, error) {
	if !f.alive || (name != "" && name != f.name) {
		return "", mux.ErrNoSession
	}
	if len(f.pending) > 0 {
		f.countdown--
		if f.countdown <= 0 {
			f.shown = f.pending[0]
			f.pending = f.pending[1:]
			f.countdown = f.lag
		}
	}
	return f.render(), nil
}

func (f *fakeMenu) render() string {
	var lines []string
	if f.haltText != "" {
		lines = append(lines, f.haltText)
	}
	if f.shown.open {
		lines = append(lines, " choose model ")
		for i, e := range f.entries {
			marker := " "
			if f.shown.highlight && f.shown.cursor == i {
				marker = "›"
			}
			lines = append(lines, fmt.Sprintf(" │ %s %s   │", marker, e))
		}
		if f.showFewer {
			// Drawn as freebuff does: the title is above the program region and stands nowhere below.
			lines = append(lines, strings.Repeat("\n", programMessageLines), " ↑  Show fewer")
			return strings.Join(lines, "\n") + "\n"
		}
		lines = append(lines, " ↑↓ choose model · Enter select · Esc cancel")
		return strings.Join(lines, "\n") + "\n"
	}
	if f.chat != "" {
		lines = append(lines, f.chat)
	}
	if f.shown.banner != "" {
		line := fmt.Sprintf("%s · %s · /model to change · Chat: New chat", f.shown.banner, "/opt/unified-webapp")
		lines = append(lines, wrapMenuText(line, 80)...)
	}
	if f.line != "" {
		lines = append(lines, "> "+f.line)
	} else {
		lines = append(lines, "Enter a coding task")
	}
	return strings.Join(lines, "\n") + "\n"
}

// wrapMenuText wraps text at width columns, breaking long words.
func wrapMenuText(text string, width int) []string {
	var out []string
	line := ""
	for _, w := range strings.Fields(text) {
		for len(w) > width {
			if line != "" {
				out = append(out, line)
				line = ""
			}
			out = append(out, w[:width])
			w = w[width:]
		}
		if line == "" {
			line = w
		} else if len(line)+1+len(w) <= width {
			line += " " + w
		} else {
			out = append(out, line)
			line = w
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

func (f *fakeMenu) List(_ context.Context, prefix string) ([]string, error) {
	if !f.alive || !strings.HasPrefix(f.name, prefix) {
		return nil, nil
	}
	out := []string{f.name}
	sort.Strings(out)
	return out, nil
}

func (f *fakeMenu) Has(_ context.Context, name string) (bool, error) {
	return f.alive && (name == f.name || name == ""), nil
}

func (f *fakeMenu) Dead(_ context.Context, name string) (bool, error) {
	if !f.alive || (name != f.name && name != "") {
		return false, mux.ErrNoSession
	}
	return false, nil
}

func (f *fakeMenu) Tag(_ context.Context, name, key string) (string, error) {
	if !f.alive || (name != f.name && name != "") {
		return "", mux.ErrNoSession
	}
	return f.tags[key], nil
}

func (f *fakeMenu) Kill(_ context.Context, name string) error {
	if name == f.name || name == "" {
		f.alive = false
	}
	return nil
}

func (f *fakeMenu) AttachCommand(name string) string { return "fake attach " + name }
