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

// QueueOrderProblems finds a Go test that cannot reach the code it tests, and a Go queue whose first
// task cannot build.
func QueueOrderProblems(defs []TaskDef) []string {
	var problems []string
	for _, t := range defs {
		for _, p := range t.FilesTouched {
			if isMisplacedGoTest(p) {
				problems = append(problems, fmt.Sprintf("task %s puts a Go test at %s: tests sit beside the code they test, in the same directory and package, never in a tests/ directory", t.Key, p))
			}
		}
	}
	return append(problems, mainComesLate(defs)...)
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
