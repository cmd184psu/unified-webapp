package seat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestEnsureModelReachesEachApprovedFamilyFromAnyStart(t *testing.T) {
	ctx := context.Background()
	prof := Freebuff()
	families := []string{"deepseek", "beam", "solar"}
	entries := map[string]string{}
	for _, m := range prof.Models {
		entries[m.Family] = m.Entry
	}
	for start := 0; start < len(fakeMenuEntries()); start++ {
		for _, fam := range families {
			fm := newFakeMenu(withMenuLag(1), withMenuStartCursor(start))
			_ = fm.Create(ctx, muxSpec("s"))
			res, err := EnsureModel(ctx, fm, "s", prof, fam)
			if err != nil {
				t.Fatalf("start %d family %s: %v", start, fam, err)
			}
			target := entries[fam]
			if !strings.Contains(res.Banner, target) {
				t.Fatalf("start %d family %s: result banner %q does not name %q", start, fam, res.Banner, target)
			}
			if !strings.HasPrefix(fm.Banner(), target) {
				t.Fatalf("start %d family %s: seat banner %q does not name %q", start, fam, fm.Banner(), target)
			}
			if res.Attempts != 1 {
				t.Fatalf("start %d family %s: Attempts = %d, want 1", start, fam, res.Attempts)
			}
			in := fm.Inputs()
			if len(in) < 3 || in[0] != "/model" || in[1] != "<Enter>" {
				t.Fatalf("start %d family %s: inputs start %v, want [/model <Enter> ...]", start, fam, in)
			}
			rest := in[2:]
			if rest[len(rest)-1] != "<Enter>" {
				t.Fatalf("start %d family %s: last input %q, want <Enter>", start, fam, rest[len(rest)-1])
			}
			enters, downs := 0, 0
			for _, s := range rest {
				switch s {
				case "<Enter>":
					enters++
				case "<Down>":
					downs++
				default:
					t.Fatalf("start %d family %s: unexpected input %q", start, fam, s)
				}
			}
			if enters != 1 {
				t.Fatalf("start %d family %s: %d Enters on the menu, want exactly 1", start, fam, enters)
			}
			if downs != res.Steps {
				t.Fatalf("start %d family %s: Steps = %d, want %d Down presses", start, fam, res.Steps, downs)
			}
		}
	}
}

func TestEnsureModelAlreadyOnTargetSendsNothing(t *testing.T) {
	ctx := context.Background()
	prof := Freebuff()
	prof.Fast = true
	fm := newFakeMenu(withMenuLag(1))
	_ = fm.Create(ctx, muxSpec("s"))
	_ = fm.SendText(ctx, "s", "/model")
	_ = fm.SendKeys(ctx, "s", "Enter")
	_, _ = fm.Capture(ctx, "s", 0)
	_ = fm.SendKeys(ctx, "s", "Enter") // selects the first entry: DeepSeek V4.1 Flash Fast
	_, _ = fm.Capture(ctx, "s", 0)
	_, _ = fm.Capture(ctx, "s", 0)
	if fm.MenuOpen() || !strings.HasPrefix(fm.Banner(), "DeepSeek V4.1 Flash Fast") {
		t.Fatalf("setup: menu open=%v banner=%q", fm.MenuOpen(), fm.Banner())
	}
	fm.inputs = nil

	res, err := EnsureModel(ctx, fm, "s", prof, "deepseek")
	if err != nil {
		t.Fatalf("EnsureModel: %v", err)
	}
	if got := fm.Inputs(); len(got) != 0 {
		t.Fatalf("recorded inputs %v, want none", got)
	}
	if res.Steps != 0 || res.Attempts != 0 {
		t.Fatalf("result Steps=%d Attempts=%d, want 0 and 0", res.Steps, res.Attempts)
	}
	if !strings.Contains(res.Banner, "DeepSeek V4.1 Flash Fast") {
		t.Fatalf("result banner %q does not name the entry", res.Banner)
	}
}

func TestEnsureModelRefusesUnapprovedFamily(t *testing.T) {
	ctx := context.Background()
	prof := Freebuff()
	for _, fam := range []string{"gpt", "claude", "flint", ""} {
		fm := newFakeMenu(withMenuLag(1))
		_ = fm.Create(ctx, muxSpec("s"))
		_, err := EnsureModel(ctx, fm, "s", prof, fam)
		if !errors.Is(err, ErrModelNotApproved) {
			t.Fatalf("family %q: err = %v, want ErrModelNotApproved", fam, err)
		}
		if got := fm.Inputs(); len(got) != 0 {
			t.Fatalf("family %q: recorded inputs %v, want none", fam, got)
		}
	}
}

func TestEnsureModelStopsOnHaltText(t *testing.T) {
	ctx := context.Background()
	prof := Freebuff()
	fm := newFakeMenu(withMenuHaltText("in use elsewhere"))
	_ = fm.Create(ctx, muxSpec("s"))
	_, err := EnsureModel(ctx, fm, "s", prof, "beam")
	if !errors.Is(err, ErrHalted) {
		t.Fatalf("err = %v, want ErrHalted", err)
	}
	if got := fm.Inputs(); len(got) != 0 {
		t.Fatalf("recorded inputs %v, want none", got)
	}
}

func TestClaimSeatSendsNewBeforeModel(t *testing.T) {
	old := resetSettle
	resetSettle = 20 * time.Millisecond
	t.Cleanup(func() { resetSettle = old })
	ctx := context.Background()

	// A reset is always sent before the model command.
	fm := newFakeMenu(withMenuLag(1))
	_ = fm.Create(ctx, muxSpec("s"))
	res, err := ClaimSeat(ctx, fm, "s", Freebuff(), "beam")
	if err != nil {
		t.Fatalf("ClaimSeat: %v", err)
	}
	if !strings.Contains(res.Banner, "Beam 1.0") {
		t.Fatalf("result banner %q does not name Beam 1.0", res.Banner)
	}
	in := fm.Inputs()
	if len(in) < 4 || in[0] != "/new" || in[1] != "<Enter>" {
		t.Fatalf("inputs start %v, want [/new <Enter> ...]", in)
	}
	modelAt := -1
	for i, s := range in {
		if s == "/model" {
			modelAt = i
			break
		}
	}
	if modelAt < 0 {
		t.Fatalf("inputs %v: no /model", in)
	}
	if !(0 < modelAt) {
		t.Fatalf("inputs %v: /new must come before /model", in)
	}

	// The reset is still sent when ContextUseLimit would have skipped it.
	prof := Freebuff()
	prof.ContextUsePattern = `DeepSeek V4\.(\d)`
	prof.ContextUseLimit = 50
	fm2 := newFakeMenu(withMenuLag(1))
	_ = fm2.Create(ctx, muxSpec("s"))
	if _, err := EnsureModel(ctx, fm2, "s", prof, "deepseek"); err != nil {
		t.Fatalf("setup selected deepseek: %v", err)
	}
	screen, _ := fm2.Capture(ctx, "s", 0)
	use, ok := ContextUse(prof, screen)
	if !ok || use > prof.ContextUseLimit {
		t.Fatalf("setup: context use %d %v, want under limit %d", use, ok, prof.ContextUseLimit)
	}
	fm2.inputs = nil
	res, err = ClaimSeat(ctx, fm2, "s", prof, "beam")
	if err != nil {
		t.Fatalf("ClaimSeat under the limit: %v", err)
	}
	if !strings.Contains(res.Banner, "Beam 1.0") {
		t.Fatalf("result banner %q does not name Beam 1.0", res.Banner)
	}
	in = fm2.Inputs()
	if len(in) < 4 || in[0] != "/new" || in[1] != "<Enter>" {
		t.Fatalf("under the limit: inputs start %v, want [/new <Enter> ...]", in)
	}
	modelAt = -1
	for i, s := range in {
		if s == "/model" {
			modelAt = i
			break
		}
	}
	if modelAt < 0 || modelAt < 2 {
		t.Fatalf("under the limit: inputs %v, want /new before /model", in)
	}
}

func TestEnsureModelRepeatsAfterAWrongPick(t *testing.T) {
	ctx := context.Background()
	prof := Freebuff()
	prof.ModelWait = Duration(50 * time.Millisecond)
	// The menu opens on Beam 1.0. The fake drops the first Enter that would close
	// the menu, so the first attempt's banner does not confirm; EnsureModel must
	// press Escape and try again.
	fm := newFakeMenu(withMenuLag(1), withMenuStartCursor(8), withMenuDropKey(2))
	_ = fm.Create(ctx, muxSpec("s"))

	res, err := EnsureModel(ctx, fm, "s", prof, "beam")
	if err != nil {
		t.Fatalf("EnsureModel: %v", err)
	}
	if res.Attempts != 2 {
		t.Fatalf("Attempts = %d, want 2", res.Attempts)
	}
	if !strings.Contains(res.Banner, "Beam 1.0") {
		t.Fatalf("result banner %q does not name Beam 1.0", res.Banner)
	}
	if !strings.HasPrefix(fm.Banner(), "Beam 1.0") {
		t.Fatalf("seat banner %q does not name Beam 1.0", fm.Banner())
	}
	if fm.MenuOpen() {
		t.Fatal("menu should be closed after the second attempt")
	}
	in := fm.Inputs()
	escape := -1
	for i, s := range in {
		if s == "<Escape>" {
			escape = i
			break
		}
	}
	if escape < 0 {
		t.Fatalf("inputs %v: no Escape after the first attempt", in)
	}
	if len(in) == 0 || in[len(in)-1] != "<Enter>" {
		t.Fatalf("inputs %v: last input should be the selecting Enter", in)
	}
}

func TestEnsureModelUnresponsiveSeat(t *testing.T) {
	ctx := context.Background()
	prof := Freebuff()
	prof.ModelWait = Duration(50 * time.Millisecond)
	fm := newFakeMenu(withMenuLag(1), withMenuIgnoreModel())
	_ = fm.Create(ctx, muxSpec("s"))

	_, err := EnsureModel(ctx, fm, "s", prof, "beam")
	if !errors.Is(err, ErrSeatUnresponsive) {
		t.Fatalf("err = %v, want ErrSeatUnresponsive", err)
	}
	want := []string{"/model", "<Enter>"}
	got := fm.Inputs()
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("recorded inputs %v, want %v", got, want)
	}
}

func TestEnsureModelCancelsWhenTargetMissing(t *testing.T) {
	ctx := context.Background()
	prof := Freebuff()
	prof.ModelWait = Duration(50 * time.Millisecond)
	fm := newFakeMenu(withMenuLag(1), withMenuOmitEntry("Beam 1.0"))
	_ = fm.Create(ctx, muxSpec("s"))
	// Select a model first so the banner has a known value to compare.
	_, err := EnsureModel(ctx, fm, "s", prof, "deepseek")
	if err != nil {
		t.Fatalf("setup selected deepseek: %v", err)
	}
	before := fm.Banner()
	if !strings.HasPrefix(before, "DeepSeek V4.1 Flash Efficient") {
		t.Fatalf("setup banner %q", before)
	}

	_, err = EnsureModel(ctx, fm, "s", prof, "beam")
	if !errors.Is(err, ErrModelNotInMenu) {
		t.Fatalf("err = %v, want ErrModelNotInMenu", err)
	}
	if fm.Banner() != before {
		t.Fatalf("Escape changed the banner: %q -> %q", before, fm.Banner())
	}
	in := fm.Inputs()
	if len(in) == 0 || in[len(in)-1] != "<Escape>" {
		t.Fatalf("inputs %v: last input should be Escape", in)
	}
	for i := 0; i < 4; i++ {
		_, _ = fm.Capture(ctx, "s", 0)
	}
	if fm.MenuOpen() {
		t.Fatal("menu should be closed after Escape")
	}
}

// A model name in the chat text above the banner must not count as the banner.
func TestEnsureModelIgnoresModelNamesInChatText(t *testing.T) {
	ctx := context.Background()
	fm := newFakeMenu(withMenuLag(1), withMenuChatText("Task: flip this seat to Beam 1.0 or Solar Pro 4"))
	_ = fm.Create(ctx, muxSpec("s"))
	res, err := EnsureModel(ctx, fm, "s", Freebuff(), "beam")
	if err != nil {
		t.Fatalf("EnsureModel: %v", err)
	}
	if len(fm.Inputs()) == 0 {
		t.Fatalf("sent nothing: the chat text was taken for the banner")
	}
	if !strings.HasPrefix(fm.Banner(), "Beam 1.0") || res.Attempts == 0 {
		t.Fatalf("banner %q, result %+v", fm.Banner(), res)
	}
}

// A stored per-seat profile has no approved models of its own: the built-in list applies.
func TestEnsureModelUsesBuiltInModelsForAStoredProfile(t *testing.T) {
	ctx := context.Background()
	stored := Profile{TmuxSession: "s", ResetCommand: "/new"}
	if got := ApprovedModels(stored); len(got) != len(Freebuff().Models) || len(got) != 3 {
		t.Fatalf("ApprovedModels = %v", got)
	}
	fm := newFakeMenu(withMenuLag(1))
	_ = fm.Create(ctx, muxSpec("s"))
	if _, err := EnsureModel(ctx, fm, "s", stored, "solar"); err != nil {
		t.Fatalf("EnsureModel: %v", err)
	}
	if !strings.HasPrefix(fm.Banner(), "Solar Pro 4") {
		t.Fatalf("banner %q", fm.Banner())
	}
	if _, err := EnsureModel(ctx, fm, "s", stored, "gpt"); !errors.Is(err, ErrModelNotApproved) {
		t.Fatalf("gpt: %v", err)
	}
}

// The menu ends in an unmarked row and does not wrap: a target above the starting entry is
// still reached, by turning round.
func TestEnsureModelTurnsRoundAtAnUnmarkedLastRow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	old := modelStepWait
	modelStepWait = 100 * time.Millisecond
	t.Cleanup(func() { modelStepWait = old })
	prof := Freebuff()
	for start := range fakeMenuEntries() {
		fm := newFakeMenu(withMenuLag(1), withMenuStartCursor(start), withMenuShowFewer())
		_ = fm.Create(ctx, muxSpec("s"))
		res, err := EnsureModel(ctx, fm, "s", prof, "deepseek")
		if err != nil {
			t.Fatalf("start %d: %v", start, err)
		}
		if !strings.HasPrefix(fm.Banner(), "DeepSeek") {
			t.Fatalf("start %d: banner %q after %+v", start, fm.Banner(), res)
		}
	}
}

// A switch that is given up leaves no menu open.
func TestEnsureModelClosesTheMenuWhenGivenUp(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	old := modelStepWait
	modelStepWait = time.Minute
	t.Cleanup(func() { modelStepWait = old })
	fm := newFakeMenu(withMenuLag(1), withMenuStartCursor(len(fakeMenuEntries())-1), withMenuShowFewer())
	_ = fm.Create(ctx, muxSpec("s"))
	if _, err := EnsureModel(ctx, fm, "s", Freebuff(), "deepseek"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the deadline", err)
	}
	if in := fm.Inputs(); in[len(in)-1] != "<Escape>" {
		t.Fatalf("inputs %v: last input should be Escape", in)
	}
}

// model-menu text in the scrollback above the program region is not an open menu; a menu in
// the program region is.
func TestModelMenuIgnoresScrollback(t *testing.T) {
	prof := Freebuff()
	scrollback := append(programTestFiller(3), "choose model")
	scrollback = append(scrollback, programTestFiller(20)...)
	old := programTestScreen(scrollback, []string{"Enter a coding task"})
	if modelMenuOpen(prof, old) {
		t.Fatalf("modelMenuOpen found the menu in scrollback: %q", old)
	}
	open := programTestScreen(scrollback, []string{
		" choose model ",
		" │ › DeepSeek V4.1 Flash Efficient │",
		" ↑↓ choose model · Enter select · Esc cancel",
		"Enter a coding task",
	})
	if !modelMenuOpen(prof, open) {
		t.Fatalf("modelMenuOpen missed the open menu: %q", open)
	}
	// A working screen has no program region, so a menu text there is not an open menu.
	working := programTestScreen(scrollback, []string{"choose model", "working..."})
	if modelMenuOpen(prof, working) {
		t.Fatalf("modelMenuOpen found a menu on a working screen: %q", working)
	}
}

// A seat found with its menu open has it closed before the reset command is typed.
func TestClaimSeatClosesAnOpenMenuFirst(t *testing.T) {
	ctx := context.Background()
	fm := newFakeMenu(withMenuLag(1))
	_ = fm.Create(ctx, muxSpec("s"))
	_ = fm.SendText(ctx, "s", "/model")
	_ = fm.SendKeys(ctx, "s", "Enter")
	if _, err := fm.Capture(ctx, "s", 0); err != nil || !fm.MenuOpen() {
		t.Fatalf("setup: menu not open (%v)", err)
	}
	before := len(fm.Inputs())
	if _, err := ClaimSeat(ctx, fm, "s", Freebuff(), "beam"); err != nil {
		t.Fatal(err)
	}
	if in := fm.Inputs()[before:]; len(in) == 0 || in[0] != "<Escape>" || !strings.HasPrefix(fm.Banner(), "Beam") {
		t.Fatalf("inputs %v, banner %q", in, fm.Banner())
	}
}

// tallMenu is the menu as freebuff drew it on 27 December 2026 in a terminal of 24 lines.
const tallMenu = ` │ ⎘ Copy invite link  Learn More ↵                                 │
 └──────────────────────────────────────────────────────────────────┘          █
 ↑↓ choose model · Tab reasoning · Enter select · Esc cancel
 PREMIUM · Strongest price-to-performance models
 ┌──────────────────────────────────────────────────────────────────────────┐
 │ › DeepSeek V4.1 Flash Fast • Balanced · Fastest · Images                 │
 │                             3x · Recommended                             │
 └──────────────────────────────────────────────────────────────────────────┘
 ┌──────────────────────────────────────────────────────────────────────────┐
 │   DeepSeek V4.1 Flash • Balanced · Steady speed · Images                 │
 │                                    2x                                    │
 └──────────────────────────────────────────────────────────────────────────┘

 POWERFUL · Frontier models like GPT-6.1 Sol and more
 ┌──────────────────────────────────────────────────────────────────────────┐
 DeepSeek V4.1 Flash Fast • Balanced · ~/start/fb-3c · /model to change · Chat:
 New chat
 ← for history · ? for help
`

func TestModelMenuTallerThanTheProgramRegionIsOpen(t *testing.T) {
	prof := Freebuff()
	if !modelMenuOpen(prof, tallMenu) {
		t.Error("the open menu is not seen")
	}
	closed := tallMenu + "╭───╮\n│  ▍Enter a coding task or / for commands │\n╰───╯\n"
	if modelMenuOpen(prof, closed) {
		t.Error("a menu above the input box is taken for an open one")
	}
}
