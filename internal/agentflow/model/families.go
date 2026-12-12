package model

import "strings"

// FamilyKey identifies one backend model (the pair AF stores labels against)
// as a single string, using the same separator the engine uses for model keys.
func FamilyKey(backend, model string) string { return backend + "\x00" + model }

// FamilyLabel is one labeled backend model.
type FamilyLabel struct {
	Backend string
	Model   string
	Family  string
}

// Families is a snapshot of family labels for backend models. A label on a
// (backend, model) pair wins; otherwise the model name is its family.
type Families struct {
	Labels map[string]string
}

// normalizeLabels ensures Labels is non-nil.
func (f *Families) normalize() {
	if f.Labels == nil {
		f.Labels = map[string]string{}
	}
}

// NewFamilies builds a Families value from a backend->model->family map.
func NewFamilies(labels map[string]map[string]string) Families {
	f := Families{Labels: map[string]string{}}
	if labels == nil {
		return f
	}
	for backend, models := range labels {
		if models == nil {
			continue
		}
		for model, family := range models {
			f.Labels[FamilyKey(backend, model)] = family
		}
	}
	return f
}

// Of resolves the family for a backend model: a label wins, else the model name.
func (f Families) Of(backend, model string) string {
	if f.Labels != nil {
		if fam, ok := f.Labels[FamilyKey(backend, model)]; ok && strings.TrimSpace(fam) != "" {
			return strings.TrimSpace(fam)
		}
	}
	return model
}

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

// SameFamily reports whether two backend/model pairs resolve to the same family.
func (f Families) SameFamily(b1, m1, b2, m2 string) bool {
	return f.Of(b1, m1) == f.Of(b2, m2)
}

// MayReview reports whether a reviewer pair may review an author pair: not the
// same pair, and not the same resolved family.
func (f Families) MayReview(authorB, authorM, reviewerB, reviewerM string) bool {
	if authorB == reviewerB && authorM == reviewerM {
		return false
	}
	return f.Of(authorB, authorM) != f.Of(reviewerB, reviewerM)
}
