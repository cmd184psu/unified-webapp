// Package prompts embeds the agentflow role prompts so the module never
// depends on prompt files being present on disk.
package prompts

import (
	"embed"
	"fmt"
)

//go:embed *.md
var files embed.FS

// Roles lists the embedded prompt names. Every agent role has one; drafter is
// the prompt of the planner role's FRD draft, polish and split stages and
// acceptance the prompt of the reviewer role's check of a finished effort
// (H31). Neither of these is a stage role of its own.
var Roles = []string{"worker", "reviewer", "planner", "plan_reviewer", "second_reader", "reword", "cleanup", "drafter", "acceptance", "judge", "merger", "merger-review", "coordinator"}

// Resume is what a model whose work was cut off is told when it carries on (R15). It asks for no answer of its own.
const Resume = "resume"

// Sections are parts of a prompt that only some tasks or plans get: about groups of files, and about research.
var Sections = []string{GroupSetup, GroupFile, GroupRepair, FileWriter, FileMend, GroupPlan, GroupReview, ResearchPlan, ResearchReview, ResearchCheck, BuildsOnNote, Researcher, NoteReviewer}

const (
	GroupSetup  = "group_setup"  // for the worker that sets a group up
	GroupFile   = "group_file"   // for a worker that writes one file of it
	GroupRepair = "group_repair" // for a worker that mends it
	FileWriter  = "file_writer"  // for the writer of a file, all files on one branch
	FileMend    = "file_mend"    // for another round of that writer
	GroupPlan   = "group_plan"   // for the planner
	GroupReview = "group_review" // for the plan reviewer

	ResearchPlan   = "research_plan"        // for the planner
	ResearchReview = "research_plan_review" // for the plan reviewer
	ResearchCheck  = "research_check"       // for the final check
	BuildsOnNote   = "builds_on_note"       // for the worker and the work reviewer of code that follows a note
	Researcher     = "researcher"           // the whole prompt of a worker that answers a question
	NoteReviewer   = "note_reviewer"        // the whole prompt of a work reviewer that reads its note
)

// Load returns the prompt text for a role, or that of a section.
func Load(role string) (string, error) {
	b, err := files.ReadFile(role + ".md")
	if err != nil {
		return "", fmt.Errorf("prompts: unknown role %q", role)
	}
	return string(b), nil
}
