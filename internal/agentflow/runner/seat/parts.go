package seat

import (
	"context"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// seatFileSize is the most one file of a task holds. A seat's file reader cuts a file off at about 50,000
// characters, and a model may not ask for the rest.
const seatFileSize = 40 << 10

// partTextSize leaves room for the lines that say which file of the task it is and where the next one is.
const partTextSize = seatFileSize - 2<<10

// longestTask is the longest text the owner lets a seat work with, in bytes.
func (a *Adapter) longestTask(ctx context.Context) int {
	var set store.Settings
	if a.Store != nil {
		if saved, err := a.Store.GetSettings(ctx); err == nil {
			set = saved
		}
	}
	return set.Tuned(store.TuneSeatTask) << 10
}

// writeTaskFiles writes a job's text into the file that the seat is told to read. A long text goes on in more files beside
// it: each names the next at its end, and only the last one has the check word.
func writeTaskFiles(first, text string) error {
	if len(text) <= seatFileSize {
		return os.WriteFile(first, []byte(text), 0o600)
	}
	texts := cutAtLines(text, partTextSize)
	for i, part := range texts {
		if err := os.WriteFile(partFile(first, i), []byte(withPartNotes(first, part, i, len(texts))), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// partFile is where part i of a task stands, counted from 0. Part 0 is the file the seat is told to read.
func partFile(first string, i int) string {
	if i == 0 {
		return first
	}
	return fmt.Sprintf("%s-part%d.md", strings.TrimSuffix(first, ".md"), i+1)
}

// lastTaskFile is the file of a task that ends with the check word.
func lastTaskFile(first string) string {
	last := first
	for i := 1; ; i++ {
		next := partFile(first, i)
		if _, err := os.Stat(next); err != nil {
			return last
		}
		last = next
	}
}

// withPartNotes says at the top which file of the task this is, and at the end which one to read next.
func withPartNotes(first, part string, i, count int) string {
	top := fmt.Sprintf("(This is file %d of %d of your task.)\n\n", i+1, count)
	if i == 0 {
		top = fmt.Sprintf("(This is file 1 of %d of your task, because the task is long. Each file names the next one at its end. Read all %d before you answer.)\n\n", count, count)
	}
	if i == count-1 {
		return top + part
	}
	return top + part + fmt.Sprintf("\n\n---\nThe task goes on. Read this file now: `%s`\n", partFile(first, i+1))
}

// cutAtLines cuts a text into pieces of at most size bytes, at the ends of lines. A line longer than that is cut
// between two characters.
func cutAtLines(text string, size int) []string {
	var pieces []string
	for len(text) > size {
		end := strings.LastIndexByte(text[:size], '\n') + 1
		if end == 0 {
			end = size
			for end > 1 && !utf8.RuneStart(text[end]) {
				end--
			}
		}
		pieces = append(pieces, text[:end])
		text = text[end:]
	}
	return append(pieces, text)
}
