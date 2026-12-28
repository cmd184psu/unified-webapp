package seat

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// fallbackFamily is the local family name that selects a free menu fallback model.
const fallbackFamily = "fallback"

// claimForJob makes an idle seat ready for a new job (H6): it keeps an open session that already runs the
// job's model (R4), or claims a new session on the job's model, using a free fallback model from the menu
// when allowed (R5). It says whether the session was reset, and gives an error when the seat cannot take
// the job: such a seat must not get the job.
func claimForJob(ctx context.Context, m mux.Multiplexer, prof Profile, req runner.Request) (reset bool, err error) {
	if req.KeepSession {
		kept, err := keepOpenSession(ctx, m, prof, req)
		if kept || err != nil {
			return false, err
		}
	}
	if req.FallbackAllowed && fallbackNeeded(req) {
		if err := resetToIdle(ctx, m, prof.TmuxSession, prof, true); err != nil {
			return false, err
		}
		return true, claimFallbackModel(ctx, m, prof, req)
	}
	if err := resetToIdle(ctx, m, prof.TmuxSession, prof, true); err != nil {
		return false, err
	}
	if modelUsedUp(req, req.SeatModel) || (req.SeatModel == "" && modelUsedUp(req, req.Family)) {
		return true, &runner.Error{Class: runner.ErrSeatBusy, Msg: "seat model is recorded used up"}
	}
	return true, putOnModel(ctx, m, prof, req)
}

// keepOpenSession reports whether the open session already runs the job's model, or that it ended on a
// used-up model and must not get the job. It sends nothing.
func keepOpenSession(ctx context.Context, m mux.Multiplexer, prof Profile, req runner.Request) (bool, error) {
	screen, err := modelScreen(ctx, m, prof.TmuxSession, prof)
	if err != nil {
		return false, err
	}
	banner := ModelBanner(screen)
	if banner != "" && (store.HomeModelMatches(banner, req.SeatModel) ||
		(req.Family != "" && ApprovedFamily(prof, banner) == req.Family)) {
		return true, nil
	}
	if banner == "" && modelUsedUp(req, req.SeatModel) {
		return false, &runner.Error{Class: runner.ErrSeatBusy, Msg: "open session ended on used-up model"}
	}
	return false, nil
}

// fallbackNeeded reports whether the job's seat model cannot be used and a free menu fallback is needed.
func fallbackNeeded(req runner.Request) bool {
	return req.SeatModel == "" || !store.IsApprovedSeatModel(req.SeatModel) || modelUsedUp(req, req.SeatModel)
}

// modelUsedUp reports whether model is recorded used up for req's seat home.
func modelUsedUp(req runner.Request, model string) bool {
	if strings.TrimSpace(model) == "" {
		return false
	}
	return slices.ContainsFunc(req.UsedUpModels, func(u string) bool { return store.HomeModelMatches(u, model) })
}

// claimFallbackModel selects the first free fallback entry of the seat's model menu, preferring the job's
// seat model when the menu offers it. A menu that cannot be read or has no free entry is closed.
func claimFallbackModel(ctx context.Context, m mux.Multiplexer, prof Profile, req runner.Request) error {
	entries, err := ReadFallbackModels(ctx, m, prof.TmuxSession, prof, req.UsedUpModels)
	if err != nil || len(entries) == 0 {
		closeModelMenu(context.WithoutCancel(ctx), m, prof.TmuxSession, prof)
		return &runner.Error{Class: runner.ErrUsageTapped, Msg: "no fallback model available"}
	}
	chosen := chooseFallback(entries, req.SeatModel)
	p := prof
	p.Models = append(append([]ApprovedModel(nil), ApprovedModels(prof)...),
		ApprovedModel{Family: fallbackFamily, Entry: store.BannerModelName(chosen)})
	res, err := EnsureModel(ctx, m, prof.TmuxSession, p, fallbackFamily)
	if err != nil {
		return fmt.Errorf("the seat %s could not be put on fallback model %s: %w", prof.TmuxSession, chosen, err)
	}
	tell(req, "seat.model", "the seat "+prof.TmuxSession+" was put on fallback model "+res.Banner)
	return nil
}

// chooseFallback picks the job's seat model when the free list offers it, else the first entry.
func chooseFallback(entries []string, seatModel string) string {
	for _, e := range entries {
		if store.HomeModelMatches(seatModel, e) {
			return e
		}
	}
	return entries[0]
}

// ReadFallbackModels opens the seat's model menu when needed and returns its free fallback entries:
// entries that are not paid, not a primary approved model and not recorded used up. Entry names come
// from store.BannerModelName. Flint entries come first, then the rest in menu order. The menu stays
// open on success; the caller selects one entry.
func ReadFallbackModels(ctx context.Context, m mux.Multiplexer, session string, prof Profile, usedUp []string) ([]string, error) {
	screen, err := m.Capture(ctx, session, 0)
	if err != nil {
		return nil, err
	}
	if halted(prof, screen) != "" {
		return nil, ErrHalted
	}
	if !modelMenuOpen(prof, screen) {
		if err := m.SendText(ctx, session, modelCommand(prof)); err != nil {
			return nil, err
		}
		if err := m.SendKeys(ctx, session, "Enter"); err != nil {
			return nil, err
		}
		if screen, err = waitForModelMenu(ctx, m, session, prof); err != nil {
			return nil, err
		}
	}
	lines, freeMenu := menuEntryLines(prof, screen)
	if len(lines) == 0 {
		return nil, fmt.Errorf("seat: the model menu of %s shows no entry", session)
	}
	return freeFallbackEntries(lines, freeMenu, usedUp), nil
}

// menuEntry is one entry line of the open model menu.
type menuEntry struct {
	text string
	// free is true when the menu marks a FREE section and the entry names FREE or sits under it.
	free bool
}

// menuEntryLines returns the entries of the open model menu in menu order. It also reports whether any
// menu line contains "FREE".
func menuEntryLines(prof Profile, screen string) (entries []menuEntry, freeMenu bool) {
	freeMenu = strings.Contains(screen, "FREE")
	underFree := false
	for _, line := range strings.Split(screen, "\n") {
		text := menuEntryText(prof, line)
		if text == "" {
			if freeMenu && strings.Contains(line, "FREE") {
				underFree = true
			}
			continue
		}
		entries = append(entries, menuEntry{text: text, free: freeMenu && (underFree || strings.Contains(text, "FREE"))})
	}
	return entries, freeMenu
}

// menuEntryText returns the entry text on one line of the open model menu, or "" for a heading, footer or
// other line that is not an entry.
func menuEntryText(prof Profile, line string) string {
	cursor := modelCursor(prof)
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.Contains(trimmed, "choose model") || strings.HasPrefix(trimmed, "↑") ||
		strings.HasPrefix(trimmed, "┌") || strings.HasPrefix(trimmed, "└") {
		return ""
	}
	if i := strings.Index(trimmed, cursor); i >= 0 {
		trimmed = trimmed[i:]
	} else if !strings.HasPrefix(trimmed, "│") && !strings.HasPrefix(trimmed, "|") {
		return ""
	}
	text := strings.Trim(trimmed, "│| ")
	text = strings.TrimSpace(strings.TrimPrefix(text, cursor))
	if text == "" || strings.EqualFold(text, "FREE") || strings.EqualFold(text, "PAID") ||
		strings.HasPrefix(text, "↑") || strings.Contains(text, "Show fewer") {
		return ""
	}
	return text
}

// freeFallbackEntries keeps the free, non-primary, not used-up entries: Flint entries first, then the
// rest in menu order. A menu with a FREE section offers only entries marked FREE or under it.
func freeFallbackEntries(lines []menuEntry, freeMenu bool, usedUp []string) []string {
	var flint, rest []string
	for _, e := range lines {
		if !menuEntryIsFree(e, freeMenu) || store.IsApprovedSeatModel(e.text) || menuEntryUsedUp(e.text, usedUp) {
			continue
		}
		if strings.HasPrefix(strings.ToLower(store.BannerModelName(e.text)), "flint") {
			flint = append(flint, e.text)
		} else {
			rest = append(rest, e.text)
		}
	}
	return append(flint, rest...)
}

// menuEntryIsFree reports whether an entry is free: entries with "$" or " • " are paid, and in a menu
// with a FREE section only entries marked FREE or under it are free.
func menuEntryIsFree(e menuEntry, freeMenu bool) bool {
	if strings.Contains(e.text, "$") || strings.Contains(e.text, " • ") {
		return false
	}
	return !freeMenu || e.free
}

// menuEntryUsedUp reports whether an entry names a model recorded used up.
func menuEntryUsedUp(entry string, usedUp []string) bool {
	return slices.ContainsFunc(usedUp, func(u string) bool { return store.HomeModelMatches(u, entry) })
}

// putOnModel switches the seat when its banner names another model than the job's, or the form of it that the
// seat's home is not set to. A seat whose model cannot be read gets no job: it may cost the account three times as much.
func putOnModel(ctx context.Context, m mux.Multiplexer, prof Profile, req runner.Request) error {
	family := req.Family
	if family == "" && strings.TrimSpace(req.SeatModel) != "" {
		family = store.SeatModelFamily(req.SeatModel)
	}
	if family == "" {
		return nil
	}
	screen, err := modelScreen(ctx, m, prof.TmuxSession, prof)
	if err != nil {
		return err
	}
	if entry, ok := approvedModelEntry(prof, family); ok && shows(ModelBanner(screen), entry) {
		return nil
	}
	res, err := EnsureModel(ctx, m, prof.TmuxSession, prof, family)
	if err != nil {
		return fmt.Errorf("the seat %s could not be put on %s: %w", prof.TmuxSession, family, err)
	}
	tell(req, "seat.model", "the seat "+prof.TmuxSession+" was put on "+res.Banner)
	return nil
}

// RecordClaimedModel records on the adapter's store the banner model the claimed seat runs, when the
// adapter has a store and the seat shows a banner. A caller invokes it after a successful claimForJob.
func (a *Adapter) RecordClaimedModel(ctx context.Context, req runner.Request) error {
	if a == nil || a.Store == nil || strings.TrimSpace(req.Backend.Name) == "" || a.Mux == nil {
		return nil
	}
	m, err := a.Mux(ctx)
	if err != nil {
		return err
	}
	_, prof, err := a.profileForReq(ctx, req)
	if err != nil {
		return err
	}
	if prof.TmuxSession == "" {
		return nil
	}
	screen, err := modelScreen(ctx, m, prof.TmuxSession, prof)
	if err != nil {
		return err
	}
	banner := store.BannerModelName(ModelBanner(screen))
	if banner == "" {
		return nil
	}
	return a.Store.SetSeatLastModel(ctx, req.Backend.Name, banner)
}

// modelScreen is what the seat shows. When that does not say which approved model it runs, the program draws its
// screen again first: a window that was opened on the seat may have cut off the line.
func modelScreen(ctx context.Context, m mux.Multiplexer, session string, prof Profile) (string, error) {
	screen, err := m.Capture(ctx, session, 0)
	if err != nil || halted(prof, screen) != "" || modelMenuOpen(prof, screen) || ApprovedFamily(prof, ModelBanner(screen)) != "" {
		return screen, err
	}
	if err := mux.Redraw(ctx, m, session); err != nil {
		return screen, err
	}
	return m.Capture(ctx, session, 0)
}

func tell(req runner.Request, kind, text string) {
	if req.OnEvent != nil {
		req.OnEvent(runner.Event{Type: kind, Text: text})
	}
}
