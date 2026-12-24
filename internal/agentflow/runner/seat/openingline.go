package seat

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// queueNudge fills in the line that starts a job on a seat: picked at random, never the one the seat or its
// home had last (H17), with the path of the task file. With a single line to choose from, asking twice in a
// row gets a "(reminder N)" tail, since nothing else can tell the two apart.
func (a *Adapter) queueNudge(prof Profile, stage int64, session string) Profile {
	a.nudgeMu.Lock()
	defer a.nudgeMu.Unlock()
	a.nudgeLoad()
	line := pickLine(openingLines(prof), a.nudgeState.Lines[session], a.nudgeState.Lines[homeKey(prof.Home)])
	recent := a.nudgeState.Texts[session]
	text := unlikeTheLast(fillLine(line, prof.QueueFile, stage), recent)
	recent = append(recent, text)
	a.nudgeState.Texts[session] = recent[max(0, len(recent)-nudgeTextsKept):]
	a.nudgeState.Lines[session] = line
	if prof.Home != "" {
		a.nudgeState.Lines[homeKey(prof.Home)] = line
	}
	a.nudgeSave()
	prof.NudgeText = text
	return prof
}

func homeKey(home string) string { return "home " + home }

// openingLines are the lines a profile may start with.
func openingLines(prof Profile) []string {
	if len(prof.NudgeTexts) > 0 {
		return prof.NudgeTexts
	}
	if prof.NudgeText != "" {
		return []string{prof.NudgeText}
	}
	return store.DefaultOpeningLines
}

// pickLine takes a line at random that the seat and its home did not have last, or else one that the seat
// did not have last.
func pickLine(lines []string, lastOfSeat, lastOfHome string) string {
	left := without(without(lines, lastOfSeat), lastOfHome)
	if len(left) == 0 {
		left = without(lines, lastOfSeat)
	}
	if len(left) == 0 {
		left = lines
	}
	return left[rand.IntN(len(left))]
}

func without(lines []string, line string) []string {
	var out []string
	for _, l := range lines {
		if l != line {
			out = append(out, l)
		}
	}
	return out
}

// fillLine puts in the path of the task file, at the end when the line does not say where: nothing else
// tells the seat where its task is.
func fillLine(line, queueFile string, stage int64) string {
	if !strings.Contains(line, "{queue}") {
		line += " {queue}"
	}
	return strings.TrimSpace(strings.NewReplacer("{queue}", queueFile, "{stage}", fmt.Sprint(stage)).Replace(line))
}

// unlikeTheLast numbers a text that was the last one typed.
func unlikeTheLast(text string, recent []string) string {
	if len(recent) == 0 || recent[len(recent)-1] != text {
		return text
	}
	numbered := text
	for i := 1; slices.Contains(recent, numbered); i++ {
		numbered = fmt.Sprintf("%s (reminder %d)", text, i)
	}
	return numbered
}
