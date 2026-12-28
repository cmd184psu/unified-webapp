package lint

import (
	"bytes"
	"fmt"
	"path"
	"slices"
	"strings"
)

// SourceEndings are the kinds of file that the limit on lines holds for.
var SourceEndings = []string{".go", ".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx", ".mts", ".py", ".cs", ".rs", ".java", ".kt", ".swift",
	".rb", ".php", ".c", ".cpp", ".cc", ".h", ".hpp", ".css", ".html", ".sh", ".sql"}

// HasLineLimit says whether a file is source code, which may have MaxFileLines lines (S1).
func HasLineLimit(file string) bool {
	return slices.Contains(SourceEndings, strings.ToLower(path.Ext(file)))
}

// CountLines counts the lines of a file. A last line without an end counts too.
func CountLines(data []byte) int {
	n := bytes.Count(data, []byte("\n"))
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	return n
}

// Generated says that a program wrote the file, by the line that such programs begin it with.
func Generated(data []byte) bool {
	head := data[:min(len(data), 500)]
	return bytes.Contains(head, []byte("Code generated")) || bytes.Contains(head, []byte("DO NOT EDIT"))
}

// TooLong says what is wrong with the length of a changed file, or nothing. A file that was too long before and does not
// get longer is let through, so that it can be mended and taken apart.
func TooLong(file string, before, after []byte) string {
	lines, had := CountLines(after), CountLines(before)
	if !HasLineLimit(file) || lines <= MaxFileLines || lines <= had || Generated(after) {
		return ""
	}
	return fmt.Sprintf("%s has %d lines, it had %d, and a file may have %d", file, lines, had, MaxFileLines)
}
