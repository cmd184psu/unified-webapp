package lint

import "testing"

// violationsForRule returns the violations that carry the named rule id.
func violationsForRule(vs []Violation, rule string) []Violation {
	var out []Violation
	for _, v := range vs {
		if v.Rule == rule {
			out = append(out, v)
		}
	}
	return out
}

// The checkbox rule must fire on real TSX: the adapter maps
// <input type="checkbox"> to the checkbox control kind.
func TestTSXAdapterCheckboxRule(t *testing.T) {
	facts, err := ExtractTS("page.tsx", []byte(`<input type="checkbox" onChange={() => {}} />`), "tsx")
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if len(facts.Controls) != 1 {
		t.Fatalf("controls: %+v", facts.Controls)
	}
	if facts.Controls[0].Kind != "checkbox" {
		t.Fatalf("kind: %q", facts.Controls[0].Kind)
	}
	got := violationsForRule(Lint(facts), "checkbox")
	if len(got) != 1 {
		t.Fatalf("checkbox violations: %+v", got)
	}
	if got[0].File != "page.tsx" || got[0].Line != 1 {
		t.Fatalf("bad location: %+v", got[0])
	}
}

// The two-word-button-label rule must fire on real TSX: the adapter reads the
// button's text children as its label.
func TestTSXAdapterButtonLabelRule(t *testing.T) {
	facts, err := ExtractTS("page.tsx", []byte(`<button onClick={() => {}}>Save Progress Now</button>`), "tsx")
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if len(facts.Controls) != 1 {
		t.Fatalf("controls: %+v", facts.Controls)
	}
	if facts.Controls[0].Kind != "button" {
		t.Fatalf("kind: %q", facts.Controls[0].Kind)
	}
	if facts.Controls[0].Label != "Save Progress Now" {
		t.Fatalf("label: %q", facts.Controls[0].Label)
	}
	got := violationsForRule(Lint(facts), "two-word-button-label")
	if len(got) != 1 {
		t.Fatalf("two-word-button-label violations: %+v", got)
	}
	if got[0].File != "page.tsx" || got[0].Line != 1 {
		t.Fatalf("bad location: %+v", got[0])
	}
}

// The style-attribute rule must fire on real TSX: the adapter reads the style
// attribute into the control's style and the file's style attributes.
func TestTSXAdapterStyleAttributeRule(t *testing.T) {
	facts, err := ExtractTS("page.tsx", []byte(`<button style={{color: "red"}} onClick={() => {}}>Go</button>`), "tsx")
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if len(facts.Controls) != 1 {
		t.Fatalf("controls: %+v", facts.Controls)
	}
	if facts.Controls[0].Style == "" {
		t.Fatalf("control style is empty: %+v", facts.Controls[0])
	}
	if len(facts.StyleAttributes) != 1 {
		t.Fatalf("style attributes: %+v", facts.StyleAttributes)
	}
	got := violationsForRule(Lint(facts), "style-attribute")
	if len(got) != 1 {
		t.Fatalf("style-attribute violations: %+v", got)
	}
	if got[0].File != "page.tsx" {
		t.Fatalf("bad file: %+v", got[0])
	}
}
