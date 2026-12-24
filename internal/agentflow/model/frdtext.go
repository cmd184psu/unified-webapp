package model

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	// numberedLine is a requirement the author numbered, such as "3.1 A loan lasts 7 days."
	numberedLine = regexp.MustCompile(`^(?:[-*]\s+)?(?:\*\*)?(\d+(?:\.\d+)+)(?:\*\*)?[.):]?\s+(.+)$`)
	headingLine  = regexp.MustCompile(`^(#{1,6})\s+(.+)$`)
	headingNum   = regexp.MustCompile(`^(\d+)[.)]?\s+`)
	bulletLine   = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s+(.+)$`)
)

// frdReader reads a requirements document written in Markdown, line by line.
type frdReader struct {
	frd      FRD
	group    string // number of the section being read
	sections int
	perGroup map[string]int
	open     *FRDRequirement // the line that following text still belongs to
	fenced   bool
}

// FRDFromMarkdown turns a requirements document into numbered lines, with no model. A line the author
// numbered keeps its number. Any other paragraph or bullet gets the next one of its section. Text before
// the first section, and the sections that explain rather than require, become the context.
func FRDFromMarkdown(text string) (FRD, error) {
	r := &frdReader{perGroup: map[string]int{}}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		r.read(strings.TrimRight(line, " \t"))
	}
	r.close()
	if len(r.frd.Requirements) == 0 {
		return FRD{}, errors.New("the document has no requirement: write each one on a line or a bullet of its own")
	}
	if r.frd.Title == "" {
		r.frd.Title = clipWords(r.frd.Requirements[0].Description, 8)
	}
	if r.frd.Objective == "" {
		r.frd.Objective = r.frd.Title
	}
	return r.frd, nil
}

func (r *frdReader) read(line string) {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "```") {
		r.fenced = !r.fenced
		r.addTo(trimmed)
		return
	}
	switch {
	case r.fenced:
		r.addTo(line)
	case trimmed == "":
		r.close()
	case headingLine.MatchString(trimmed):
		r.heading(trimmed)
	case numberedLine.MatchString(trimmed):
		m := numberedLine.FindStringSubmatch(trimmed)
		r.start(m[1], m[2])
	case bulletLine.MatchString(trimmed) && r.open == nil:
		r.start("", bulletLine.FindStringSubmatch(trimmed)[1])
	case bulletLine.MatchString(trimmed) && line == trimmed && r.open.ID == "":
		r.close()
		r.start("", bulletLine.FindStringSubmatch(trimmed)[1])
	case r.open != nil:
		r.addTo(trimmed)
	default:
		r.start("", trimmed)
	}
}

func (r *frdReader) heading(line string) {
	r.close()
	m := headingLine.FindStringSubmatch(line)
	level, title := len(m[1]), strings.TrimSpace(m[2])
	if level == 1 && r.frd.Title == "" {
		r.frd.Title = title
		return
	}
	r.sections++
	r.group = fmt.Sprint(r.sections)
	if n := headingNum.FindStringSubmatch(title); n != nil {
		r.group = n[1]
		title = strings.TrimSpace(title[len(n[0]):])
	}
	r.frd.Groups = append(r.frd.Groups, FRDGroup{ID: r.group, Title: title})
}

// explains says whether the section being read gives background, not requirements.
func (r *frdReader) explains() bool {
	if len(r.frd.Groups) == 0 {
		return true
	}
	switch strings.ToLower(r.frd.Groups[len(r.frd.Groups)-1].Title) {
	case "purpose", "objective", "overview", "introduction", "background", "context", "terms", "glossary", "definitions":
		return true
	}
	return false
}

func (r *frdReader) start(id, text string) {
	r.close()
	r.open = &FRDRequirement{ID: id, Group: r.group, Description: strings.TrimSpace(text)}
}

func (r *frdReader) addTo(line string) {
	if r.open == nil {
		r.start("", line)
		return
	}
	r.open.Description += "\n" + line
}

// close files the line being read: a numbered one is a requirement wherever it stands.
func (r *frdReader) close() {
	if r.open == nil || r.fenced {
		return
	}
	line := *r.open
	r.open = nil
	if line.ID == "" && r.explains() {
		r.background(line.Description)
		return
	}
	if line.ID == "" {
		line.ID = r.nextID()
	} else if g := groupOf(line.ID); g != "" {
		line.Group = g
	}
	r.frd.Requirements = append(r.frd.Requirements, line)
}

func (r *frdReader) nextID() string {
	for {
		r.perGroup[r.group]++
		id := fmt.Sprintf("%s.%d", r.group, r.perGroup[r.group])
		if requirementIndex(r.frd.Requirements, id) < 0 {
			return id
		}
	}
}

func (r *frdReader) background(text string) {
	if r.frd.Objective == "" {
		r.frd.Objective = text
		return
	}
	if r.frd.Context != "" {
		r.frd.Context += "\n"
	}
	r.frd.Context += text
}

func clipWords(s string, n int) string {
	words := strings.Fields(s)
	if len(words) > n {
		words = words[:n]
	}
	return strings.Join(words, " ")
}

// RequirementLines is the requirements as a model reads them: one line each, under its number.
func RequirementLines(f FRD) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n%s\n", f.Title, f.Objective)
	if f.Context != "" {
		fmt.Fprintf(&b, "\n%s\n", f.Context)
	}
	for _, c := range f.Constraints {
		fmt.Fprintf(&b, "\nConstraint: %s", c)
	}
	group := "\x00"
	titles := map[string]string{}
	for _, g := range f.Groups {
		titles[g.ID] = g.Title
	}
	for _, r := range f.Requirements {
		if r.Group != group {
			group = r.Group
			fmt.Fprintf(&b, "\n\n## %s %s\n", r.Group, titles[r.Group])
		}
		fmt.Fprintf(&b, "\n%s %s", r.ID, r.Description)
	}
	for _, ac := range f.AcceptanceCriteria {
		fmt.Fprintf(&b, "\n%s (for %s) %s", ac.ID, strings.Join(ac.Requirements, ", "), ac.Criterion)
	}
	for _, o := range f.OutOfScope {
		fmt.Fprintf(&b, "\nNot part of this work: %s", o)
	}
	return b.String() + "\n"
}
