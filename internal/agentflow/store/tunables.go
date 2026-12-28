package store

import (
	"strconv"
	"strings"
)

// Tunable is a whole-number setting with a built-in default (S5). Adding a row here is all a new one
// needs: it is read, checked, stored and shown from this table.
type Tunable struct {
	Key     string `json:"key"`
	Group   string `json:"group"`
	Label   string `json:"label"`
	Help    string `json:"help"`
	Default int    `json:"default"`
	Min     int    `json:"min"`
	Max     int    `json:"max"`
	Unit    string `json:"unit,omitempty"` // of a limit on the computer's use, which the page shows as a slider
}

// Keys of the tunables, for Settings.Tuned.
const (
	TuneFollowUps   = "follow_up_limit"
	TuneJudgments   = "judgment_limit"
	TuneUsageCheck  = "usage_check_minutes"
	TuneGroupFiles  = "group_files"
	TuneLinesAround = "research_lines_around"
	TuneLinesShown  = "research_lines_shown"
	TuneOtherClaims = "research_other_claims"
	// TuneNoteCorrections is how often a note goes back to its writer because of claims its reviewer doubts.
	TuneNoteCorrections = "research_corrections"
	TuneReaderRun       = "reviewer_command_minutes"
	// TuneSeatTask is the longest text of a job that a seat gets.
	TuneSeatTask   = "seat_task_kib"
	TuneCheckAgain = "check_again"
	TuneStepBack   = "check_step_back"
	TuneTakeChecks = "take_checks"
	TuneProcessors = "processors_most"
	TuneMemoryFree = "min_free_mem_gb"
	TuneDiskBusy   = "disk_busy_most"
	TuneGrokSeats  = "grok_seats_per_home"
)

// Tunables lists them in the order the settings page shows them.
var Tunables = []Tunable{
	{Key: TuneFollowUps, Group: groupWork, Label: "Missing files per task", Default: 3, Min: 0, Max: 20,
		Help: "How many times a task may ask for a file it does not own and wait for it. After that, asking counts as a failed try."},
	{Key: TuneJudgments, Group: groupWork, Label: "Planner's turns per task", Default: 3, Min: 0, Max: 20,
		Help: "How many times the planner may rewrite, split or overrule for one task that keeps failing. After that the task is held."},
	{Key: TuneCheckAgain, Group: groupWork, Label: "Extra tries of a failed check", Default: 1, Min: 0, Max: 5,
		Help: "How many times a failed check runs again on the same code. When it passes then, what failed is only noted, unless the test is part of the work. 0 takes every failure at its word."},
	{Key: TuneGroupFiles, Group: groupWork, Label: "Files written together", Default: 8, Min: 0, Max: 30,
		Help: "The most files the planner may put in one group. The files of a group are written at the same time by different models and are tested and reviewed together. 0 makes no groups."},
	{Key: TuneLinesAround, Group: groupWork, Label: "Research: lines around a cited place", Default: 3, Min: 0, Max: 50,
		Help: "A research note says for each claim which lines of a file it was read in. The work reviewer sees those lines and this many before and after them."},
	{Key: TuneLinesShown, Group: groupWork, Label: "Research: most lines of one place", Default: 80, Min: 5, Max: 1000,
		Help: "The most lines the work reviewer sees of one cited place, in a file or in a program. The rest is left out."},
	{Key: TuneOtherClaims, Group: groupWork, Label: "Research: claims of other notes", Default: 60, Min: 0, Max: 1000,
		Help: "The work reviewer of a note also sees what the notes beside it say about the same source, so that two notes do not contradict each other. This many claims at most."},
	{Key: TuneNoteCorrections, Group: groupWork, Label: "Research: corrections of a note", Default: 1, Min: 0, Max: 5,
		Help: "How many times a note goes back to its writer when the work reviewer doubts some of its claims. What is still doubted after that is marked as less sure, with the reason."},
	{Key: TuneReaderRun, Group: groupWork, Label: "Minutes for one command of a work reviewer", Default: 3, Min: 1, Max: 60,
		Help: "AF runs the project's checks before a review. A work reviewer that runs them all again only loses time, so its commands are stopped after this long. A single test fits in."},
	{Key: TuneSeatTask, Group: groupWork, Label: "Longest task for a seat, in KiB", Default: 320, Min: 40, Max: 2000,
		Help: "A seat reads a file of 40 KiB in one go, so a longer task comes in several files. A task over this limit goes to a model outside the seats."},
	{Key: TuneProcessors, Group: groupMac, Label: "Processors", Default: 75, Min: 5, Max: 100, Unit: "%",
		Help: "AF starts nothing new while more than this much of the processors is in use, by all programs together."},
	{Key: TuneMemoryFree, Group: groupMac, Label: "Memory that stays free", Default: 3, Min: 1, Max: 10000, Unit: "GB",
		Help: "With less than this free, AF starts nothing new. It also stops one of its checks and repeats it later."},
	{Key: TuneDiskBusy, Group: groupMac, Label: "Disk activity", Default: 60, Min: 5, Max: 100, Unit: "%",
		Help: "AF starts nothing new while the disks are busy for more than this much of the time."},
	{Key: TuneStepBack, Group: groupMac, Label: "How far checks step back", Default: 10, Min: 0, Max: 19,
		Help: "A project's checks can take every processor. The higher this is, the more they give way to AF's pages and to your own programs. 0 lets them compete."},
	{Key: TuneTakeChecks, Group: groupMac, Label: "Checks for other computers", Default: 2, Min: 0, Max: 64,
		Help: "How many checks this computer runs at once for builds on other computers, when it has room. 0 for a computer you work on yourself."},
	{Key: TuneUsageCheck, Group: groupAccounts, Label: "Minutes between checks of an account that does not answer", Default: 15, Min: 1, Max: 1440,
		Help: "While an account is used up or a model does not answer, AF asks it something tiny this often and carries on as soon as it answers."},
	{Key: TuneGrokSeats, Group: groupAccounts, Label: "Grok seats per home", Default: 1, Min: 1, Max: 6,
		Help: "How many Grok seats each home has on each computer. They share one account and its usage, so more seats use it up faster. A seat that is working stays until AF starts again."},
}

func (t Tunable) info() SettingInfo {
	kind := KindNumber
	if t.Unit != "" {
		kind = KindSlider
	}
	return SettingInfo{Key: t.Key, Group: t.Group, Label: t.Label, Help: t.Help, Kind: kind, Default: strconv.Itoa(t.Default)}
}

// Sliders are the limits on how much of the computer AF may use.
func Sliders() []Tunable {
	var out []Tunable
	for _, t := range Tunables {
		if t.Unit != "" {
			out = append(out, t)
		}
	}
	return out
}

func tunable(key string) (Tunable, bool) {
	for _, t := range Tunables {
		if t.Key == key {
			return t, true
		}
	}
	return Tunable{}, false
}

// parseTunables reads every tunable from the stored values; one that is not stored has its default.
func parseTunables(m map[string]string) (map[string]int, error) {
	out := map[string]int{}
	for _, t := range Tunables {
		raw := strings.TrimSpace(m[t.Key])
		if raw == "" {
			out[t.Key] = t.Default
			continue
		}
		v, err := validateInt(t.Key, raw, t.Min, t.Max)
		if err != nil {
			return nil, err
		}
		out[t.Key] = v
	}
	return out, nil
}

// Tuned is the value of a tunable.
func (s Settings) Tuned(key string) int {
	if v, ok := s.tuned[key]; ok {
		return v
	}
	t, _ := tunable(key)
	return t.Default
}
