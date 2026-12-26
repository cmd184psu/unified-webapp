package research

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Evidence is what stands at the places a note cites.
type Evidence struct {
	// Text shows each claim with what was found at its places, for the work reviewer.
	Text string
	// Problems are the places that do not exist, in words for the worker.
	Problems []string
	// Code is what the tools showed of programs. It must not end up in the note (N5).
	Code []string
}

// answerMark starts a tool's answer about one address.
const answerMark = "=== "

// Answers reads what a tool printed about several addresses. An address with nothing to show has no answer.
func Answers(output string) map[string]string {
	answers := map[string]string{}
	for _, part := range strings.Split("\n"+output, "\n"+answerMark)[1:] {
		address, text, _ := strings.Cut(part, "\n")
		if text = strings.Trim(text, "\n"); strings.TrimSpace(text) != "" {
			answers[strings.TrimSpace(address)] = text
		}
	}
	return answers
}

// AddressesIn lists the addresses of one program file that the claims cite, each once.
func (r *Reader) AddressesIn(claims []Claim, file string) []string {
	var out []string
	for _, claim := range claims {
		for _, p := range claim.Places {
			if p.Address == "" || slices.Contains(out, p.Address) {
				continue
			}
			if found, err := r.find(p.Source); err == nil && found == file {
				out = append(out, p.Address)
			}
		}
	}
	return out
}

// String is the place as the note writes it.
func (p Place) String() string {
	switch {
	case p.Address != "":
		return fmt.Sprintf("{%s:%s}", p.Source, p.Address)
	case p.From == p.To:
		return fmt.Sprintf("{%s:%d}", p.Source, p.From)
	}
	return fmt.Sprintf("{%s:%d-%d}", p.Source, p.From, p.To)
}

// Gather fetches every place the claims cite and shows it once: later claims name the line it stands under. A place
// that does not exist is a problem, not an error.
func Gather(ctx context.Context, r *Reader, claims []Claim) (Evidence, error) {
	var ev Evidence
	var text strings.Builder
	shownUnder := map[Place]int{}
	for _, claim := range claims {
		fmt.Fprintf(&text, "### Line %d [%s]\n\n%s\n\n", claim.Line, claim.Mark, claim.Text)
		for _, place := range claim.Places {
			if line, ok := shownUnder[place]; ok {
				fmt.Fprintf(&text, "%s: shown under line %d\n\n", place, line)
				continue
			}
			shown, err := r.Fetch(ctx, place)
			var missing *NotThere
			if errors.As(err, &missing) {
				ev.Problems = append(ev.Problems, fmt.Sprintf("line %d: %s", claim.Line, missing.Why))
				continue
			}
			if err != nil {
				return ev, err
			}
			shownUnder[place] = claim.Line
			if place.Address != "" {
				ev.Code = append(ev.Code, shown)
				shown = firstLines(shown, r.MostLines)
			}
			fmt.Fprintf(&text, "%s\n\n```\n%s\n```\n\n", place, strings.TrimRight(shown, "\n"))
		}
	}
	ev.Text = text.String()
	return ev, nil
}

// firstLines cuts a long answer of a tool, which begins with what matters most.
func firstLines(text string, most int) string {
	lines := strings.Split(text, "\n")
	if most <= 0 || len(lines) <= most {
		return text
	}
	return fmt.Sprintf("%s\n(%d more lines)", strings.Join(lines[:most], "\n"), len(lines)-most)
}

// copiedLines is how many lines in a row must match before a passage counts as copied. A single line, such as
// a name or a return, can match by chance.
const copiedLines = 3

// Copied returns the first line of a passage in the note that repeats code shown by a tool, or 0.
func Copied(note string, code []string) int {
	lines := trimmedLines(note)
	for _, shown := range code {
		source := trimmedLines(shown)
		for at := 0; at+copiedLines <= len(lines); at++ {
			passage := lines[at : at+copiedLines]
			if !slices.Contains(passage, "") && holds(source, passage) {
				return at + 1
			}
		}
	}
	return 0
}

func trimmedLines(text string) []string {
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return lines
}

func holds(source, passage []string) bool {
	for at := 0; at+len(passage) <= len(source); at++ {
		if slices.Equal(source[at:at+len(passage)], passage) {
			return true
		}
	}
	return false
}
