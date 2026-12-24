package engine

import (
	"fmt"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// Texts in lines that a model can read. The tool a seat opens files with cuts a line off after 2000
// characters, and a planner likes to write a whole task as one line.

// longestLine is the most characters code puts on one line of a text for a model.
const longestLine = 1500

// shortLines breaks lines that are too long, between two sentences where it can. Shorter lines stay as they are.
func shortLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = breakLine(line)
	}
	return strings.Join(lines, "\n")
}

func breakLine(line string) string {
	var out strings.Builder
	for len(line) > longestLine {
		at := breakPoint(line)
		if at < 0 {
			break
		}
		out.WriteString(line[:at] + "\n")
		line = line[at+1:]
	}
	return out.String() + line
}

// breakPoint is the space at which a long line is broken: after the last sentence that fits, else the last
// space, neither inside a quoted text; else any last space. It is -1 when there is none.
func breakPoint(line string) int {
	sentence, word, last := -1, -1, -1
	var quote byte
	for i := 0; i < longestLine; i++ {
		switch c := line[i]; {
		case c == quote:
			quote = 0
		case quote == 0 && (c == '`' || c == '"'):
			quote = c
		case c != ' ' || i == 0:
		case quote != 0:
			last = i
		default:
			last, word = i, i
			if strings.IndexByte(".;:!?", line[i-1]) >= 0 {
				sentence = i
			}
		}
	}
	for _, at := range []int{sentence, word} {
		if at > 0 {
			return at
		}
	}
	return last
}

// planToRead is a plan as a file that a seat opens: the plan as JSON, and the long texts of its tasks below it.
// Text inside JSON cannot be broken into lines.
func planToRead(p schema.PlanOut) string {
	tasks := make([]schema.PlanTask, len(p.Tasks))
	var texts strings.Builder
	for i, t := range p.Tasks {
		if len(t.Prompt) > longestLine {
			fmt.Fprintf(&texts, "\n\n## Prompt of %s\n\n%s", t.ID, shortLines(t.Prompt))
			t.Prompt = promptBelow(t.ID)
		}
		tasks[i] = t
	}
	p.Tasks = tasks
	return planJSON(p) + texts.String() + "\n"
}

// promptBelow stands in a plan to read where a task's long text was.
func promptBelow(task string) string {
	return fmt.Sprintf("(the full text is below, under \"Prompt of %s\")", task)
}
