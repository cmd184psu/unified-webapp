package model

// KindResearch marks a task that answers a question and ends in a note, not in code (design N1, N7).
const KindResearch = "research"

// IsResearch says whether the task writes a note instead of code.
func (t TaskDef) IsResearch() bool { return t.Kind == KindResearch }

// ResearchTool is a program that the research tasks of a project may run (N2, N11).
type ResearchTool struct {
	Name string `json:"name"`
	// Use tells a worker how to run the tool.
	Use string `json:"use"`
	// Show is a shell command that prints what stands at addresses of a program. It finds the program in $FILE
	// and the addresses in $ADDRESSES, and starts each answer with a line "=== address". What matters most about an
	// address comes first in its answer: the work reviewer sees only the first lines of a long one.
	Show string `json:"show,omitempty"`
}

// ResearchSetup is what a project lets its research tasks use.
type ResearchSetup struct {
	Tools []ResearchTool `json:"tools,omitempty"`
	// Read are the folders and files outside the project that its tasks may read.
	Read []string `json:"read,omitempty"`
	// Barred are the folders that no task of the project may read (T29).
	Barred []string `json:"barred,omitempty"`
}
