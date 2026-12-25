// Package research reads the notes that research tasks write: their claims, the places the claims were read at,
// and how sure they are (design N3, N8).
package research

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The marks a claim can have, the surest first.
const (
	Confirmed = "confirmed"
	Partial   = "partial"
	Guess     = "guess"
	NotFound  = "not found"
)

// sureness orders the marks that can be lowered.
var sureness = []string{Guess, Partial, Confirmed}

// Place is where a claim was read: lines of a file, or an address in a program.
type Place struct {
	Source   string
	Address  string
	From, To int
}

// Claim is one statement of a note.
type Claim struct {
	Line   int
	Mark   string
	Text   string
	Places []Place
}

var (
	claimLine   = regexp.MustCompile(`^\s*- \[([^\]]*)\]\s*(.*)$`)
	lastPlace   = regexp.MustCompile(`\s*\{+([^{}]*)\}+\s*$`) // models double the braces now and then
	placeParts  = regexp.MustCompile(`^(.+):(?:(0[xX][0-9a-fA-F]+)|([0-9]+)(?:-([0-9]+))?)$`)
	cutAddress  = regexp.MustCompile(`0[xX][0-9a-fA-F]*(?:\.\.\.|…)[0-9a-fA-F]*`)
	triedSoFar  = regexp.MustCompile(`(?i)\btried\b`)
	claimFormat = "write it as `- [confirmed] What is true. {file:12-20}` or `{program:0x1234}`"
)

// ReadNote returns the claims of a note, and what is wrong with it in words a worker can act on.
func ReadNote(note string) ([]Claim, []string) {
	var claims []Claim
	var problems []string
	for i, line := range strings.Split(note, "\n") {
		if !isClaim(line) {
			continue
		}
		claim, problem := readClaim(i+1, line)
		if problem != "" {
			problems = append(problems, fmt.Sprintf("line %d: %s", i+1, problem))
			continue
		}
		claims = append(claims, claim)
	}
	if len(claims) == 0 && len(problems) == 0 {
		problems = append(problems, "the note has no claim; "+claimFormat)
	}
	return claims, problems
}

// isClaim says whether a line starts like a claim. A list item that is a link does not.
func isClaim(line string) bool {
	m := claimLine.FindStringSubmatch(line)
	return m != nil && !strings.HasPrefix(m[2], "(")
}

func readClaim(number int, line string) (Claim, string) {
	m := claimLine.FindStringSubmatch(line)
	claim := Claim{Line: number, Mark: strings.ToLower(strings.TrimSpace(m[1]))}
	if claim.Mark != NotFound && !slices.Contains(sureness, claim.Mark) {
		return claim, fmt.Sprintf("[%s] is not a mark; use confirmed, partial, guess or not found", m[1])
	}
	var problem string
	claim.Text, claim.Places, problem = splitPlaces(m[2])
	switch {
	case problem != "":
		return claim, problem
	case claim.Text == "":
		return claim, "the claim says nothing; " + claimFormat
	case claim.Mark == NotFound && !triedSoFar.MatchString(claim.Text):
		return claim, "say what you tried: `- [not found] What you looked for. Tried: where and how.`"
	case claim.Mark != NotFound && len(claim.Places) == 0:
		return claim, "the claim does not say where it was read; " + claimFormat
	case cutAddress.MatchString(claim.Text):
		return claim, "write " + cutAddress.FindString(claim.Text) + " in full; nobody can look up part of an address"
	}
	return claim, ""
}

// splitPlaces takes the places off the end of a claim.
func splitPlaces(text string) (string, []Place, string) {
	var places []Place
	for {
		m := lastPlace.FindStringSubmatchIndex(text)
		if m == nil {
			return strings.TrimSpace(text), places, ""
		}
		place, ok := readPlace(text[m[2]:m[3]])
		if !ok {
			return "", nil, fmt.Sprintf("{%s} is not a place; use {file:12}, {file:12-20} or {program:0x1234}", text[m[2]:m[3]])
		}
		places = append([]Place{place}, places...)
		text = text[:m[0]]
	}
}

func readPlace(text string) (Place, bool) {
	m := placeParts.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return Place{}, false
	}
	place := Place{Source: strings.TrimSpace(m[1]), Address: m[2]}
	if place.Address != "" {
		return place, true
	}
	place.From, _ = strconv.Atoi(m[3]) // digits only; a number too large to be a line is no line of any file
	place.To = place.From
	if m[4] != "" {
		place.To, _ = strconv.Atoi(m[4])
	}
	return place, place.From > 0 && place.To >= place.From
}

// Lower marks the claim on a line as less sure and writes the reason under it. It never makes a claim surer.
// Change the last claim first: the reason is a new line, and moves the lines below it.
func Lower(note string, line int, mark, why string) (string, bool) {
	lines := strings.Split(note, "\n")
	if line < 1 || line > len(lines) || !isClaim(lines[line-1]) {
		return note, false
	}
	claim, _ := readClaim(line, lines[line-1])
	now, wanted := slices.Index(sureness, claim.Mark), slices.Index(sureness, mark)
	if wanted < 0 || wanted >= now {
		return note, false
	}
	start := strings.Index(lines[line-1], "[")
	end := strings.Index(lines[line-1], "]")
	indent := lines[line-1][:strings.Index(lines[line-1], "-")]
	lines[line-1] = lines[line-1][:start+1] + mark + lines[line-1][end:]
	reason := indent + "  - Review: " + strings.Join(strings.Fields(why), " ")
	return strings.Join(slices.Insert(lines, line, reason), "\n"), true
}

// SameSource reports whether two notes cite a place in the same file or program.
func SameSource(a, b []Claim) bool {
	sources := map[string]bool{}
	for _, claim := range a {
		for _, place := range claim.Places {
			sources[path.Base(place.Source)] = true
		}
	}
	for _, claim := range b {
		for _, place := range claim.Places {
			if sources[path.Base(place.Source)] {
				return true
			}
		}
	}
	return false
}

// ShortNames names the files of some folders without saying where the folders lie. Places are found by these names
// too. An entry may also be a single file.
func ShortNames(note string, folders []string) string {
	for _, folder := range folders {
		note = strings.ReplaceAll(note, strings.TrimSuffix(folder, "/")+"/", "")
		note = strings.ReplaceAll(note, folder, path.Base(folder))
	}
	return note
}
