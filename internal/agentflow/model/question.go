package model

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// FRDQuestion is one point about the requirements to settle with the owner before building (F3, F4).
type FRDQuestion struct {
	ID     int64 `json:"id"`
	Effort int64 `json:"effort"`
	Stage  int64 `json:"stage,omitempty"`
	// FRDRevision is the revision its wording was written against.
	FRDRevision int `json:"frd_revision,omitempty"`
	// RewordAfter is the newest stage when the owner last answered in their own words.
	RewordAfter int64  `json:"-"`
	Source      string `json:"source"` // the role that asked
	// Kind is conflict, unclear or missing.
	Kind    string `json:"kind"`
	Problem string `json:"problem"`
	// Lines are the requirement lines it is about, word for word.
	Lines []QuotedLine `json:"lines"`
	// Changes are the wording proposed to settle it.
	Changes    []LineChange `json:"changes"`
	State      string       `json:"state"`
	Answer     string       `json:"answer,omitempty"`
	AnsweredBy string       `json:"answered_by,omitempty"`
	Created    int64        `json:"created"`
	Answered   int64        `json:"answered,omitempty"`
}

// QuotedLine is text copied from a requirement.
type QuotedLine struct {
	Requirement string `json:"requirement"`
	Text        string `json:"text"`
}

// LineChange is new wording for one requirement or acceptance criterion. An id the requirements do not have adds a
// line; empty text takes the line out.
type LineChange struct {
	Requirement string `json:"requirement"`
	Text        string `json:"text"`
}

// ChangeFRD puts agreed wording into the requirements.
func ChangeFRD(f FRD, changes []LineChange) (FRD, error) {
	reqs, criteria := slices.Clone(f.Requirements), slices.Clone(f.AcceptanceCriteria)
	for _, c := range changes {
		id := strings.TrimSpace(c.Requirement)
		if id == "" {
			return f, fmt.Errorf("a change names no requirement")
		}
		text := withoutName(id, c.Text)
		if criterionName.MatchString(id) && requirementIndex(reqs, id) < 0 {
			criteria = changeCriterion(criteria, reqs, id, text)
			continue
		}
		reqs = changeLine(reqs, id, text)
	}
	if len(reqs) == 0 {
		return f, fmt.Errorf("the changes leave no requirement")
	}
	f.Requirements, f.AcceptanceCriteria = reqs, criteria
	return f, nil
}

var (
	criterionName = regexp.MustCompile(`^AC\d+$`)
	servesLines   = regexp.MustCompile(`^\(for ([^)]*)\)\s*`) // as RequirementLines writes a criterion
	onlyNumber    = regexp.MustCompile(`^\d+$`)
)

// withoutName takes a line's name off the front of its text. Models read each line with its name in front (see
// RequirementLines) and often write it back the same way. A bare number may belong to the text.
func withoutName(id, text string) string {
	text = strings.TrimSpace(text)
	if onlyNumber.MatchString(id) {
		return text
	}
	for strings.HasPrefix(text, id+" ") || strings.HasPrefix(text, id+":") {
		text = strings.TrimSpace(text[len(id)+1:])
	}
	return text
}

// changeCriterion is changeLine for an acceptance criterion. A new one that does not say what it is for is for the
// whole work.
func changeCriterion(criteria []FRDAC, reqs []FRDRequirement, id, text string) []FRDAC {
	at := slices.IndexFunc(criteria, FRDAC{ID: id}.sameName)
	if text == "" {
		if at < 0 {
			return criteria
		}
		return slices.Delete(criteria, at, at+1)
	}
	if at < 0 {
		at = len(criteria)
		criteria = append(criteria, FRDAC{ID: id, Requirements: requirementNames(reqs)})
	}
	if m := servesLines.FindStringSubmatch(text); m != nil {
		criteria[at].Requirements = strings.Fields(strings.ReplaceAll(m[1], ",", " "))
		text = text[len(m[0]):]
	}
	criteria[at].Criterion = text
	return criteria
}

func (c FRDAC) sameName(other FRDAC) bool { return c.ID == other.ID }

func requirementNames(reqs []FRDRequirement) []string {
	var names []string
	for _, r := range reqs {
		names = append(names, r.ID)
	}
	return names
}

func changeLine(reqs []FRDRequirement, id, text string) []FRDRequirement {
	at := requirementIndex(reqs, id)
	switch {
	case at < 0 && text == "":
		return reqs
	case at < 0 && strings.Contains(id, " "):
		return changeLine(reqs, nextLineName(reqs), id+": "+text)
	case at < 0:
		return insertLine(reqs, FRDRequirement{ID: id, Group: groupOf(id), Description: text})
	case text == "":
		return append(reqs[:at:at], reqs[at+1:]...)
	}
	reqs[at].Description = text
	return reqs
}

// nextLineName is the next free number after the last line: "R11" after "R10", "3.3" after "3.2". A model that wants to
// change a sentence outside the numbered lines names it in words, and no plan can name a line like that. The words stay
// in front of the text, because they can be half of the sentence ("Do not touch").
func nextLineName(reqs []FRDRequirement) string {
	if len(reqs) == 0 {
		return "1"
	}
	last := reqs[len(reqs)-1].ID
	front := strings.TrimRight(last, "0123456789")
	highest := 0
	for _, r := range reqs {
		number, err := strconv.Atoi(strings.TrimPrefix(r.ID, front))
		if err == nil && strings.HasPrefix(r.ID, front) {
			highest = max(highest, number)
		}
	}
	return front + strconv.Itoa(highest+1)
}

func requirementIndex(reqs []FRDRequirement, id string) int {
	for i, r := range reqs {
		if r.ID == id {
			return i
		}
	}
	return -1
}

// insertLine puts a new line after the last one of its group, or at the end.
func insertLine(reqs []FRDRequirement, line FRDRequirement) []FRDRequirement {
	at := len(reqs)
	for i, r := range reqs {
		if line.Group != "" && r.Group == line.Group {
			at = i + 1
		}
	}
	out := append([]FRDRequirement(nil), reqs[:at]...)
	return append(append(out, line), reqs[at:]...)
}

// groupOf is the section of a line id: "3" for "3.2".
func groupOf(id string) string {
	if i := strings.LastIndexByte(id, '.'); i > 0 {
		return id[:i]
	}
	return ""
}

// QuoteStands says whether a quoted line is really in the requirements.
func QuoteStands(f FRD, q QuotedLine) bool {
	want := squeeze(q.Text)
	at := requirementIndex(f.Requirements, strings.TrimSpace(q.Requirement))
	return want != "" && at >= 0 && strings.Contains(squeeze(f.Requirements[at].Description), want)
}

// WordsStand says whether the requirements hold these words, in a numbered line or in the text around them, where the
// rules for the whole work stand.
func WordsStand(f FRD, words string) bool {
	want := squeeze(words)
	return want != "" && strings.Contains(squeeze(RequirementLines(f)), want)
}

// markup is what a model drops or changes when it copies a line, though the words are the same.
var markup = strings.NewReplacer("*", "", "`", "", "_", "", "\"", "", "“", "", "”", "", "'", "", "‘", "", "’", "")

// squeeze keeps only the words of a text, so a copied line is recognised.
func squeeze(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(markup.Replace(s)), " "))
}
