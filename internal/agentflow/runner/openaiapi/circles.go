package openaiapi

import "strings"

// finishCircles is the finish reason of a reply that AF stopped because the model was thinking in circles.
const finishCircles = "circles"

// Some models end up asking themselves nearly the same question again and again until their reply is full, which takes
// many minutes. In the last circleLines longer lines of such a reply there are only a few different beginnings.
// Tried on 2154 recorded replies: it found the 31 that went in circles, and no other.
const (
	circleStart  = 30 // letters of a line that count as its beginning; shorter lines say nothing
	circleLines  = 60
	circleStarts = 3
)

// circles watches a model's thinking while it arrives.
type circles struct {
	line strings.Builder
	last []string // the beginnings of the last lines
}

// add takes the next piece and says whether the model is going in circles.
func (c *circles) add(text string) bool {
	for {
		before, after, ended := strings.Cut(text, "\n")
		c.line.WriteString(before)
		if !ended {
			return false
		}
		line := []rune(strings.TrimSpace(c.line.String()))
		c.line.Reset()
		if len(line) >= circleStart && c.repeats(string(line[:circleStart])) {
			return true
		}
		text = after
	}
}

func (c *circles) repeats(start string) bool {
	c.last = append(c.last, start)
	if len(c.last) < circleLines {
		return false
	}
	c.last = c.last[len(c.last)-circleLines:]
	different := map[string]bool{}
	for _, s := range c.last {
		different[s] = true
	}
	return len(different) <= circleStarts
}
