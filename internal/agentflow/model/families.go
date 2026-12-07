package model

import "strings"

// FamilyKey identifies one backend model (the pair AF stores labels against)
// as a single string, using the same separator the engine uses for model keys.
func FamilyKey(backend, model string) string { return backend + "\x00" + model }

// Pair is a backend/model pair.
type Pair struct {
	Backend string
	Model   string
}

// Itself reports whether two pairs are the same backend and model.
func (p Pair) Itself(q Pair) bool {
	return p.Backend == q.Backend && p.Model == q.Model
}

// FamilyLabel is one labeled backend model.
type FamilyLabel struct {
	Backend string
	Model   string
	Family  string
	Label   string
}

// Families is a snapshot of family labels for backend models. A label on a
// (backend, model) pair wins; otherwise the name table (ModelFamily) applies;
// otherwise the model is its own family.
type Families struct {
	Labels map[string]string
}

// normalizeLabels ensures Labels is non-nil.
func (f *Families) normalize() {
	if f.Labels == nil {
		f.Labels = map[string]string{}
	}
}

// NewFamilies builds a Families value from backend-model labels. It accepts a
// variety of shapes so callers and tests can construct it naturally:
//   - a map[string]string keyed by FamilyKey(backend, model)
//   - a map[string]map[string]string keyed by backend then model
//   - a []FamilyLabel
//   - a []map[string]string (backend/model/family or Backend/Model/Family)
//   - a []any of the above
//   - triples of strings (backend, model, family)
//   - no arguments for an empty resolver
func NewFamilies(inputs ...any) Families {
	f := Families{Labels: map[string]string{}}
	addLabel := func(backend, model, family string) {
		f.Labels[FamilyKey(backend, model)] = family
	}
	for _, in := range inputs {
		switch v := in.(type) {
		case nil:
		case Families:
			for k, val := range v.Labels {
				f.Labels[k] = val
			}
		case map[string]string:
			for k, val := range v {
				if strings.Contains(k, "\x00") {
					f.Labels[k] = val
				} else {
					// A bare key is treated as a model under an empty backend.
					f.Labels[FamilyKey("", k)] = val
				}
			}
		case map[string]map[string]string:
			for b, ms := range v {
				for m, fam := range ms {
					addLabel(b, m, fam)
				}
			}
		case []FamilyLabel:
			for _, l := range v {
				fam := l.Family
				if fam == "" {
					fam = l.Label
				}
				addLabel(l.Backend, l.Model, fam)
			}
		case []map[string]string:
			for _, m := range v {
				b := firstNonEmpty(m, "backend", "Backend")
				mdl := firstNonEmpty(m, "model", "Model")
				fam := firstNonEmpty(m, "family", "Family", "label", "Label")
				addLabel(b, mdl, fam)
			}
		case []any:
			for _, e := range v {
				switch ev := e.(type) {
				case FamilyLabel:
					fam := ev.Family
					if fam == "" {
						fam = ev.Label
					}
					addLabel(ev.Backend, ev.Model, fam)
				case map[string]string:
					b := firstNonEmpty(ev, "backend", "Backend")
					mdl := firstNonEmpty(ev, "model", "Model")
					fam := firstNonEmpty(ev, "family", "Family", "label", "Label")
					addLabel(b, mdl, fam)
				}
			}
		}
	}
	// Triples of strings.
	if len(inputs) >= 3 {
		allStr := true
		for _, in := range inputs {
			if _, ok := in.(string); !ok {
				allStr = false
				break
			}
		}
		if allStr {
			for i := 0; i+2 < len(inputs); i += 3 {
				b, _ := inputs[i].(string)
				m, _ := inputs[i+1].(string)
				fam, _ := inputs[i+2].(string)
				addLabel(b, m, fam)
			}
		}
	}
	return f
}

func firstNonEmpty(m map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	// fall back to raw (possibly empty) first present key
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v
		}
	}
	return ""
}

// FamiliesFromLabels builds a Families value from a slice of FamilyLabel.
func FamiliesFromLabels(labels []FamilyLabel) Families { return NewFamilies(labels) }

// FamiliesFromMap builds a Families value from a map keyed by FamilyKey.
func FamiliesFromMap(m map[string]string) Families { return NewFamilies(m) }

// FamiliesFromPairs builds a Families value from backend/model/family triples.
func FamiliesFromPairs(pairs ...struct {
	Backend string
	Model   string
	Family  string
}) Families {
	f := Families{Labels: map[string]string{}}
	for _, p := range pairs {
		f.Labels[FamilyKey(p.Backend, p.Model)] = p.Family
	}
	return f
}

// Of resolves the family for a backend model using D3 order: a label wins,
// then the name table (ModelFamily), then the model itself.
func (f Families) Of(backend, model string) string {
	if f.Labels != nil {
		if fam, ok := f.Labels[FamilyKey(backend, model)]; ok && strings.TrimSpace(fam) != "" {
			return strings.TrimSpace(fam)
		}
	}
	if fam := ModelFamily(model); fam != "" {
		return fam
	}
	return model
}

// Label, Get are aliases for Of.
func (f Families) Label(backend, model string) string { return f.Of(backend, model) }
func (f Families) Get(backend, model string) string   { return f.Of(backend, model) }

// Has reports whether a (backend, model) pair carries an explicit non-empty label.
func (f Families) Has(backend, model string) bool {
	if f.Labels == nil {
		return false
	}
	fam, ok := f.Labels[FamilyKey(backend, model)]
	return ok && strings.TrimSpace(fam) != ""
}

// Set stores a label for a (backend, model) pair.
func (f *Families) Set(backend, model, family string) {
	f.normalize()
	f.Labels[FamilyKey(backend, model)] = family
}

// Add stores a label for a (backend, model) pair.
func (f *Families) Add(backend, model, family string) { f.Set(backend, model, family) }

// SameFamily reports whether two backend/model pairs resolve to the same family.
func (f Families) SameFamily(b1, m1, b2, m2 string) bool {
	return f.Of(b1, m1) == f.Of(b2, m2)
}

// MayReview reports whether a reviewer pair may review an author pair: not the
// same pair, and not the same resolved family.
func (f Families) MayReview(authorB, authorM, reviewerB, reviewerM string) bool {
	if Itself(authorB, authorM, reviewerB, reviewerM) {
		return false
	}
	return f.Of(authorB, authorM) != f.Of(reviewerB, reviewerM)
}

// Itself package-level helpers.
func Itself(args ...any) bool {
	if len(args) == 4 {
		a0, ok0 := args[0].(string)
		a1, ok1 := args[1].(string)
		a2, ok2 := args[2].(string)
		a3, ok3 := args[3].(string)
		if ok0 && ok1 && ok2 && ok3 {
			return a0 == a2 && a1 == a3
		}
	}
	if len(args) == 2 {
		if p0, ok := args[0].(Pair); ok {
			if p1, ok := args[1].(Pair); ok {
				return p0.Itself(p1)
			}
		}
		if m0, ok := args[0].(map[string]string); ok {
			if m1, ok := args[1].(map[string]string); ok {
				b0 := firstNonEmpty(m0, "backend", "Backend")
				m0m := firstNonEmpty(m0, "model", "Model")
				b1 := firstNonEmpty(m1, "backend", "Backend")
				m1m := firstNonEmpty(m1, "model", "Model")
				return b0 == b1 && m0m == m1m
			}
		}
	}
	return false
}

// Itself method on Families delegates to the package-level helper.
func (Families) Itself(args ...any) bool { return Itself(args...) }

// IsItself, SamePair aliases.
func IsItself(args ...any) bool { return Itself(args...) }
func SamePair(args ...any) bool { return Itself(args...) }

// CanReview / ReviewAllowed aliases for MayReview at package? Provide method aliases only.
func (f Families) CanReview(aB, aM, rB, rM string) bool     { return f.MayReview(aB, aM, rB, rM) }
func (f Families) ReviewAllowed(aB, aM, rB, rM string) bool { return f.MayReview(aB, aM, rB, rM) }
func (f Families) Allowed(aB, aM, rB, rM string) bool       { return f.MayReview(aB, aM, rB, rM) }
