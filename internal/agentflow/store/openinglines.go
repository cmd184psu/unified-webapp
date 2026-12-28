package store

import (
	"encoding/json"
	"slices"
	"strings"
)

// DefaultOpeningLines start a seat's job until the owner writes others. The path of the task file follows
// each line, or stands where the line says {queue}. Every line gives an order: a seat
// told to "take a look" looked, wrote no result, and asked whether to do the task.
var DefaultOpeningLines = []string{
	"do this task: {queue}",
	"can you do this task? {queue}",
	"please do the whole job in {queue}",
	"work through {queue} from start to end",
	"please carry out the task in {queue}",
}

const openingLinesKey = "opening_lines"

// openingLinesMin lets AF pick a line that neither the seat nor its home had last (H17).
const openingLinesMin = 3

// parseOpeningLines reads the stored list: trimmed, each line once, in the owner's order.
func parseOpeningLines(v string) ([]string, error) {
	if v == "" {
		return DefaultOpeningLines, nil
	}
	var stored, out []string
	if json.Unmarshal([]byte(v), &stored) != nil {
		return nil, Invalid(openingLinesKey, "must be a list of lines")
	}
	for _, line := range stored {
		if line = strings.TrimSpace(line); line != "" && !slices.Contains(out, line) {
			out = append(out, line)
		}
	}
	if len(out) < openingLinesMin {
		return nil, Invalid(openingLinesKey, "keep at least three different lines, so AF never has to repeat one")
	}
	return out, nil
}
