package model

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

var (
	reIDToken = regexp.MustCompile(`\b[A-Z]{1,3}[-_.]?\d+\b`)
	reIDLabel = regexp.MustCompile(`^\s*([A-Z]{1,3})[-_.]?(\d+)\s*:`)
	reIDParts = regexp.MustCompile(`^([A-Z]{1,3})[-_.]?\d+$`)
)

// normID canonicalises an FRD id by dropping the optional separator between
// its letters and digits and upper-casing the letters, so "FR-0", "FR0" and
// "fr.0" all compare equal.
func normID(id string) string {
	var b strings.Builder
	for _, r := range id {
		switch r {
		case '-', '_', '.':
			continue
		}
		if r >= 'a' && r <= 'z' {
			b.WriteRune(r - ('a' - 'A'))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// QueueCoverageProblems checks a compiled queue against the FRD it came from
// (H14). A criterion label that looks like an FRD id (same letters, such as R
// or AC) must be one, so the compiler's own numbering cannot collide with the
// FRD's and pull in the wrong requirement text. Every requirement and every
// acceptance criterion must be cited by some task (a requirement also counts
// when a cited criterion belongs to it), so a requirement no task builds is
// found at compile time. A Go test file may not sit in a tests/ or test/
// directory: it cannot reach the package main code it tests. The result is
// empty when the queue is sound or the FRD carries no ids.
func QueueCoverageProblems(f FRD, defs []TaskDef) []string {
	ids := map[string]bool{}
	prefixes := map[string]bool{}
	add := func(id string) {
		if id == "" {
			return
		}
		id = normID(id)
		if id == "" {
			return
		}
		ids[id] = true
		if m := reIDParts.FindStringSubmatch(id); m != nil {
			prefixes[m[1]] = true
		}
	}
	for _, r := range f.Requirements {
		add(r.ID)
	}
	for _, ac := range f.AcceptanceCriteria {
		add(ac.ID)
	}
	var problems []string
	cited := map[string]bool{}
	seenLabel := map[string]bool{}
	for _, t := range defs {
		for _, a := range t.Acceptance {
			if m := reIDLabel.FindStringSubmatch(a); m != nil && prefixes[m[1]] && !ids[m[1]+m[2]] && !seenLabel[m[1]+m[2]] {
				seenLabel[m[1]+m[2]] = true
				problems = append(problems, fmt.Sprintf("task %s cites %s%s, which is not an FRD id: cite only FRD ids and number your own steps differently (for example T3.1)", t.Key, m[1], m[2]))
			}
			for _, tok := range reIDToken.FindAllString(a, -1) {
				tok = normID(tok)
				if ids[tok] {
					cited[tok] = true
				}
			}
		}
		hasPersisted := false
		hasModel := false
		for _, p := range t.FilesTouched {
			if isMisplacedGoTest(p) {
				problems = append(problems, fmt.Sprintf("task %s puts a Go test at %s: tests sit beside the code they test, in the same directory and package, never in a tests/ directory", t.Key, p))
			}
			if isPersistedDataFile(p) {
				hasPersisted = true
			}
			if isModelFile(p) {
				hasModel = true
			}
		}
		if hasPersisted && !hasModel {
			for _, p := range t.FilesTouched {
				if isPersistedDataFile(p) {
					problems = append(problems, fmt.Sprintf("task %s touches migration/store/schema/database file %s without a declaring model file in files_touched: a persisted field or column needs its declaring model file", t.Key, p))
				}
			}
		}
	}
	problems = append(problems, mainComesLate(defs)...)
	if len(ids) == 0 {
		return problems
	}
	var uncited []string
	for _, ac := range f.AcceptanceCriteria {
		if ac.ID != "" && !cited[normID(ac.ID)] {
			uncited = append(uncited, ac.ID)
		}
	}
	linked := map[string]bool{}
	for _, ac := range f.AcceptanceCriteria {
		if cited[normID(ac.ID)] {
			for _, r := range ac.Requirements {
				linked[normID(r)] = true
			}
		}
	}
	for _, r := range f.Requirements {
		if r.ID != "" && !cited[normID(r.ID)] && !linked[normID(r.ID)] {
			uncited = append([]string{r.ID}, uncited...)
		}
	}
	if len(uncited) > 0 {
		problems = append(problems, "no task cites "+strings.Join(uncited, ", ")+": every FRD requirement and acceptance criterion must appear as the label of at least one task's acceptance criterion")
	}
	return problems
}

// isPersistedDataFile reports whether p is a migration, store, schema or database
// file: a task that touches such a file to add a persisted field or column must
// also list the declaring model file in files_touched.
func isPersistedDataFile(p string) bool {
	if IsTestFile(p) {
		return false
	}
	p = strings.ReplaceAll(p, "\\", "/")
	// Markdown (and other) documentation is never a persisted data file, even
	// when its path or name contains words such as "database" or "migration".
	docExt := strings.ToLower(path.Ext(p))
	switch docExt {
	case ".md", ".markdown", ".mdx", ".rst", ".txt":
		return false
	}
	lower := strings.ToLower(p)
	base := path.Base(p)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	lowerStem := strings.ToLower(stem)
	switch strings.ToLower(ext) {
	case ".sql", ".db", ".sqlite", ".sqlite3":
		return true
	}
	// The output-schema package holds the JSON schemas of model replies, not a database schema.
	if strings.HasPrefix(lower, "internal/agentflow/schema/") {
		return false
	}
	segments := strings.Split(lower, "/")
	for _, seg := range segments {
		switch seg {
		case "store", "stores", "schema", "schemas", "migration", "migrations", "database", "databases", "db":
			return true
		}
	}
	if strings.Contains(lowerStem, "migrat") {
		return true
	}
	if strings.Contains(lowerStem, "schema") {
		return true
	}
	// "store" must be a filename component, not a substring of an unrelated
	// word such as "restore": split the stem on non-alphanumeric boundaries
	// (and camelCase transitions) before comparing.
	for _, comp := range splitNameComponents(stem) {
		cl := strings.ToLower(comp)
		if cl == "store" || cl == "stores" {
			return true
		}
	}
	if strings.Contains(lowerStem, "database") {
		return true
	}
	if lowerStem == "db" {
		return true
	}
	return false
}

// splitNameComponents breaks a filename stem into its constituent words, splitting
// on non-alphanumeric characters and camelCase transitions, so that "store" can be
// matched as a whole component rather than as a substring of "restore".
func splitNameComponents(s string) []string {
	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		if i > 0 {
			prev := runes[i-1]
			split := false
			if prev >= 'a' && prev <= 'z' && r >= 'A' && r <= 'Z' {
				split = true
			}
			if prev >= '0' && prev <= '9' && r >= 'A' && r <= 'Z' {
				split = true
			}
			if prev >= 'A' && prev <= 'Z' && r >= 'A' && r <= 'Z' && i+1 < len(runes) {
				next := runes[i+1]
				if next >= 'a' && next <= 'z' {
					split = true
				}
			}
			if split {
				b.WriteRune('_')
			}
		}
		b.WriteRune(r)
	}
	return strings.FieldsFunc(b.String(), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'))
	})
}

// isModelFile reports whether p is a declaring model file.
func isModelFile(p string) bool {
	if IsTestFile(p) {
		return false
	}
	p = strings.ReplaceAll(p, "\\", "/")
	base := path.Base(p)
	ext := path.Ext(base)
	// A declaring model file must be source code capable of declaring a model:
	// documentation, configuration and data files cannot declare one, even when
	// their path or name contains "model".
	switch ext {
	case ".go", ".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx", ".mts", ".py", ".cs", ".rs", ".java", ".kt", ".swift", ".rb", ".php", ".c", ".cpp", ".cc", ".h", ".hpp":
	default:
		return false
	}
	lower := strings.ToLower(p)
	stem := strings.TrimSuffix(base, ext)
	segments := strings.Split(lower, "/")
	for _, seg := range segments {
		if seg == "model" || seg == "models" {
			return true
		}
	}
	for _, comp := range splitNameComponents(stem) {
		cl := strings.ToLower(comp)
		if cl == "model" || cl == "models" {
			return true
		}
	}
	return false
}

func isMisplacedGoTest(p string) bool {
	if !strings.HasSuffix(p, "_test.go") {
		return false
	}
	switch path.Base(path.Dir(p)) {
	case "tests", "test":
		return true
	}
	return false
}

// mainComesLate finds a Go queue whose first task writes code in the module
// root while main.go belongs to a later task. The build after that first task
// fails for want of a main function, and the worker that adds one is stopped
// by the scope check, so no model can pass the task.
func mainComesLate(defs []TaskDef) []string {
	first := -1
	for i, t := range defs {
		for _, p := range t.FilesTouched {
			if strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") && !strings.Contains(p, "/") {
				first = i
			}
		}
		if first >= 0 {
			break
		}
	}
	if first < 0 {
		return nil
	}
	has := func(t TaskDef) bool {
		for _, p := range t.FilesTouched {
			if p == "main.go" {
				return true
			}
		}
		return false
	}
	if has(defs[first]) {
		return nil
	}
	for _, t := range defs[first+1:] {
		if has(t) {
			return []string{fmt.Sprintf("task %s is the first to write Go code in the module root but main.go comes later in %s: the build fails until a main function exists, so put main.go (with a minimal main function) in %s and let later tasks extend it", defs[first].Key, t.Key, defs[first].Key)}
		}
	}
	return nil
}

// RepairCoverage adds, to the task that builds the requirement, a criterion
// for each acceptance criterion no task cites (H33). A compiler that keeps the
// requirements straight but forgets one of their criteria would otherwise fail
// the coverage rule three times and halt the queue; the criterion's own wording
// from the FRD is exact, so the engine can write the line itself. It adds
// nothing for a criterion whose requirements no task cites, which is a real
// omission only the compiler can fix. defs is not changed; added names each
// criterion and the task that took it.
func RepairCoverage(f FRD, defs []TaskDef) (out []TaskDef, added []string) {
	out = make([]TaskDef, len(defs))
	copy(out, defs)
	cites := func(t TaskDef, id string) bool {
		for _, a := range t.Acceptance {
			for _, tok := range reIDToken.FindAllString(a, -1) {
				if normID(tok) == normID(id) {
					return true
				}
			}
		}
		return false
	}
	for _, ac := range f.AcceptanceCriteria {
		if ac.ID == "" || ac.Criterion == "" {
			continue
		}
		done := false
		for _, t := range out {
			done = done || cites(t, ac.ID)
		}
		for _, rid := range ac.Requirements {
			for i := range out {
				if done || !cites(out[i], rid) {
					continue
				}
				out[i].Acceptance = append(append([]string{}, out[i].Acceptance...), ac.ID+": "+ac.Criterion)
				added = append(added, ac.ID+" to "+out[i].Key)
				done = true
			}
		}
	}
	return out, added
}
