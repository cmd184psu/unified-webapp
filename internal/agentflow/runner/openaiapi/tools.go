package openaiapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// ExecFunc runs one shell command for the bash tool inside the stage's
// sandbox and returns its combined output and exit status. The composition
// root supplies it; a non-nil error means the command could not be run at all.
type ExecFunc func(ctx context.Context, req runner.Request, command string) (output string, exit int, err error)

type toolDef struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

func def(name, desc string, props map[string]any, required ...string) toolDef {
	var d toolDef
	d.Type = "function"
	d.Function.Name = name
	d.Function.Description = desc
	if required == nil {
		required = []string{}
	}
	d.Function.Parameters = map[string]any{"type": "object", "properties": props, "required": required}
	return d
}

func prop(typ, desc string) map[string]any { return map[string]any{"type": typ, "description": desc} }

const (
	maxReadBytes   = 256 << 10
	maxToolOutput  = 64 << 10
	maxGrepMatches = 200
	maxListEntries = 500
	bashTimeout    = 10 * time.Minute
)

// toolsFor lists the tools a role is offered. Write tools exist only for the
// roles that edit the worktree; bash needs the sandbox hook.
func (a *Adapter) toolsFor(role string) []toolDef {
	ts := []toolDef{
		def("read", "Read a text file in the working directory. Optional start (1-based line) and limit (lines).",
			map[string]any{"path": prop("string", "file path"), "start": prop("integer", "first line"), "limit": prop("integer", "number of lines")}, "path"),
		def("list", "List the entries of a directory in the working directory; directories end with /.",
			map[string]any{"path": prop("string", "directory path, default .")}),
		def("grep", "Search files for a regular expression; prints path:line:text.",
			map[string]any{"pattern": prop("string", "Go regular expression"), "path": prop("string", "directory or file, default ."), "glob": prop("string", "only files matching this glob, e.g. **/*.go")}, "pattern"),
		def("glob", "Find files whose path matches a glob such as **/*.go.",
			map[string]any{"pattern": prop("string", "glob; ** crosses directories")}, "pattern"),
	}
	if runner.WritesWorktree(role) {
		ts = append(ts,
			def("write", "Create or replace a file with the given content.",
				map[string]any{"path": prop("string", "file path"), "content": prop("string", "full file content")}, "path", "content"),
			def("edit", "Replace one exact occurrence of old with new in a file; fails if old is missing or appears more than once.",
				map[string]any{"path": prop("string", "file path"), "old": prop("string", "exact text to replace"), "new": prop("string", "replacement text")}, "path", "old", "new"))
	}
	if a.Exec != nil {
		ts = append(ts, def("bash", "Run a shell command in the working directory inside the sandbox. Programs it starts in the background end with the command.",
			map[string]any{"command": prop("string", "shell command")}, "command"))
	}
	return ts
}

// runTool executes one tool call and returns the text the model sees. A
// refusal or failure is reported to the model as text, never as a run failure.
func (a *Adapter) runTool(ctx context.Context, req runner.Request, name, rawArgs string) string {
	var args struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Old     string `json:"old"`
		New     string `json:"new"`
		Pattern string `json:"pattern"`
		Glob    string `json:"glob"`
		Command string `json:"command"`
		Start   int    `json:"start"`
		Limit   int    `json:"limit"`
	}
	if strings.TrimSpace(rawArgs) == "" {
		rawArgs = "{}"
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "error: arguments are not valid JSON: " + err.Error()
	}
	writer := runner.WritesWorktree(req.Role)
	var out string
	var err error
	switch name {
	case "read":
		out, err = toolRead(req.Workdir, args.Path, args.Start, args.Limit)
	case "list":
		out, err = toolList(req.Workdir, args.Path)
	case "grep":
		out, err = toolGrep(req.Workdir, args.Pattern, args.Path, args.Glob)
	case "glob":
		out, err = toolGlob(req.Workdir, args.Pattern)
	case "write":
		if !writer {
			return "error: the " + req.Role + " role cannot write files"
		}
		out, err = toolWrite(req.Workdir, args.Path, args.Content)
	case "edit":
		if !writer {
			return "error: the " + req.Role + " role cannot edit files"
		}
		out, err = toolEdit(req.Workdir, args.Path, args.Old, args.New)
	case "bash":
		if a.Exec == nil {
			return "error: no shell is available"
		}
		if why := denyCommand(args.Command); why != "" {
			return "error: command refused: " + why
		}
		limit := cmp.Or(req.CommandLimit, bashTimeout)
		cctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		var code int
		var outPayload string
		var execErr error
		outPayload, code, execErr = a.Exec(cctx, req, args.Command)
		switch {
		case execErr == nil:
			out = fmt.Sprintf("%s\nexit %d", clip(outPayload), code)
		case ctx.Err() != nil:
			return ""
		case cctx.Err() != nil:
			return fmt.Sprintf("error: stopped after %s, the longest a command may take here. %s", limit, req.CommandHint)
		case errors.Is(execErr, exec.ErrWaitDelay):
			// The command exited but a child process still holds a pipe open;
			// return what was read and tell the model.
			out = fmt.Sprintf("%s\nexit %d\nchild process kept the pipe open", clip(outPayload), code)
		default:
			return "error: " + execErr.Error()
		}
	default:
		return "error: unknown tool " + name
	}
	if err != nil {
		return "error: " + err.Error()
	}
	return out
}

func clip(s string) string {
	if len(s) <= maxToolOutput {
		return s
	}
	return s[:maxToolOutput/2] + "\n... output cut ...\n" + s[len(s)-maxToolOutput/2:]
}

var errOutside = errors.New("path is outside the worktree")

// isDotenv reports whether a file name is a dotenv file, which no tool reads.
func isDotenv(p string) bool {
	base := filepath.Base(p)
	a, _ := filepath.Match("*.env", base)
	b, _ := filepath.Match("*.env.*", base)
	return a || b
}

// resolve maps a model-supplied path to a real path inside the worktree. The
// deepest existing ancestor is resolved through symlinks so a link inside the
// worktree cannot lead out of it.
func resolve(root, p string) (string, error) {
	if p == "" {
		p = "."
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	full := p
	if !filepath.IsAbs(p) {
		full = filepath.Join(root, p)
	}
	full = filepath.Clean(full)
	probe, tail := full, ""
	for {
		if _, err := os.Lstat(probe); err == nil {
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		tail = filepath.Join(filepath.Base(probe), tail)
		probe = parent
	}
	realProbe, err := filepath.EvalSymlinks(probe)
	if err != nil {
		return "", err
	}
	real := filepath.Join(realProbe, tail)
	if real != realRoot && !strings.HasPrefix(real, realRoot+string(filepath.Separator)) {
		return "", errOutside
	}
	if isDotenv(real) {
		return "", errors.New("dotenv files are not readable or writable")
	}
	return real, nil
}

func toolRead(root, p string, start, limit int) (string, error) {
	full, err := resolve(root, p)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	if len(b) > maxReadBytes && start == 0 && limit == 0 {
		return string(b[:maxReadBytes]) + "\n... file cut at 256 KiB; pass start and limit to read on ...", nil
	}
	if start > 0 || limit > 0 {
		lines := strings.Split(string(b), "\n")
		if start < 1 {
			start = 1
		}
		if start > len(lines) {
			return "", nil
		}
		end := len(lines)
		if limit > 0 && start-1+limit < end {
			end = start - 1 + limit
		}
		return strings.Join(lines[start-1:end], "\n"), nil
	}
	return string(b), nil
}

func toolList(root, p string) (string, error) {
	full, err := resolve(root, p)
	if err != nil {
		return "", err
	}
	ents, err := os.ReadDir(full)
	if err != nil {
		return "", err
	}
	var names []string
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() {
			n += "/"
		}
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) > maxListEntries {
		names = append(names[:maxListEntries], "... more entries ...")
	}
	return strings.Join(names, "\n"), nil
}

func toolWrite(root, p, content string) (string, error) {
	if p == "" {
		return "", errors.New("path is required")
	}
	full, err := resolve(root, p)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("wrote %d bytes to %s", len(content), p), nil
}

func toolEdit(root, p, old, repl string) (string, error) {
	if old == "" {
		return "", errors.New("old must not be empty")
	}
	full, err := resolve(root, p)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	switch n := strings.Count(string(b), old); {
	case n == 0:
		return "", errors.New("old text not found in " + p)
	case n > 1:
		return "", fmt.Errorf("old text appears more than once in %s (%d times); include more context", p, n)
	}
	if err := os.WriteFile(full, []byte(strings.Replace(string(b), old, repl, 1)), 0o644); err != nil {
		return "", err
	}
	return "edited " + p, nil
}

// walk visits the regular files under dir (relative paths with forward
// slashes), skipping .git and dotenv files.
func walk(root, dir string, visit func(rel string, full string) bool) error {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || isDotenv(p) {
			return nil
		}
		rel, err := filepath.Rel(realRoot, p)
		if err != nil {
			return nil
		}
		if !visit(filepath.ToSlash(rel), p) {
			return filepath.SkipAll
		}
		return nil
	})
}

func toolGrep(root, pattern, p, glob string) (string, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", fmt.Errorf("bad pattern: %w", err)
	}
	full, err := resolve(root, p)
	if err != nil {
		return "", err
	}
	var gre *regexp.Regexp
	if glob != "" {
		if gre, err = globRegexp(glob); err != nil {
			return "", err
		}
	}
	var out []string
	err = walk(root, full, func(rel, path string) bool {
		if gre != nil && !gre.MatchString(rel) {
			return true
		}
		b, err := os.ReadFile(path)
		if err != nil || len(b) > 4<<20 || strings.IndexByte(string(b[:min(len(b), 8000)]), 0) >= 0 {
			return true
		}
		for i, line := range strings.Split(string(b), "\n") {
			if re.MatchString(line) {
				if len(line) > 300 {
					line = line[:300] + "..."
				}
				out = append(out, fmt.Sprintf("%s:%d:%s", rel, i+1, line))
				if len(out) >= maxGrepMatches {
					return false
				}
			}
		}
		return true
	})
	if err != nil {
		return "", err
	}
	if len(out) == 0 {
		return "no matches", nil
	}
	return strings.Join(out, "\n"), nil
}

func toolGlob(root, pattern string) (string, error) {
	gre, err := globRegexp(pattern)
	if err != nil {
		return "", err
	}
	full, err := resolve(root, ".")
	if err != nil {
		return "", err
	}
	var out []string
	_ = walk(root, full, func(rel, _ string) bool {
		if gre.MatchString(rel) {
			out = append(out, rel)
		}
		return len(out) < maxListEntries
	})
	sort.Strings(out)
	if len(out) == 0 {
		return "no files match", nil
	}
	return strings.Join(out, "\n"), nil
}

// globRegexp turns a glob into a regular expression over slash-separated
// relative paths: * stays inside a directory, ** crosses directories.
func globRegexp(g string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(g); i++ {
		switch c := g[i]; c {
		case '*':
			if i+1 < len(g) && g[i+1] == '*' {
				i++
				if i+1 < len(g) && g[i+1] == '/' {
					i++
					b.WriteString("(?:.*/)?")
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

var (
	shellSplitRE = regexp.MustCompile("[;&|\n`()]+")
	envAssignRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
)

// gitWriteVerbs are the git subcommands that change repository state or reach
// a remote. Only agentflow commits; the sandbox also binds the git directories
// read-only, so this is the first of two layers.
var gitWriteVerbs = map[string]bool{
	"add": true, "commit": true, "branch": false, "tag": true, "stash": true, "push": true, "reset": true,
	"checkout": true, "switch": true, "merge": true, "rebase": true, "cherry-pick": true, "worktree": true,
	"config": true, "restore": true, "rm": true, "mv": true, "clean": true, "apply": true, "am": true,
	"fetch": true, "pull": true, "clone": true, "remote": true, "revert": true, "update-ref": true, "submodule": true,
}

// outsideRoots are search starting points that read far beyond the repository: the disk root and
// the home directories, where macOS asks the owner to allow access to Documents, Desktop, Music
// and Photos for every search.
var outsideRoots = []string{"/", "/Users", "/home", "/Volumes", "~", "$HOME", "${HOME}"}

// searchesOutsideRepo says a recursive search command starts from the disk root or a home directory.
func searchesOutsideRepo(first string, args []string) bool {
	recursive := first == "find" || first == "du" || first == "tree" || first == "rg" || first == "ag"
	for _, w := range args {
		if first == "grep" || first == "egrep" || first == "fgrep" || first == "ls" {
			if strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.ContainsAny(w, "rR") || w == "--recursive" {
				recursive = true
			}
		}
	}
	if !recursive {
		return false
	}
	for _, w := range args {
		w = strings.Trim(w, "'\"")
		if strings.HasPrefix(w, "-") {
			continue
		}
		for _, root := range outsideRoots {
			if w == root || (root != "/" && strings.HasPrefix(w, root+"/")) {
				return true
			}
		}
	}
	return false
}

// entersOutsideRoot says a cd or pushd goes to the disk root or to where home directories are:
// a command run there, such as a test runner looking for its tests, walks all of it.
func entersOutsideRoot(args []string) bool {
	roots := []string{"/", "/Users", "/home", "/Volumes"}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, home)
	}
	for _, w := range args {
		w = strings.Trim(w, "'\"")
		if strings.HasPrefix(w, "-") {
			continue
		}
		return slices.Contains(roots, filepath.Clean(w))
	}
	return false
}

// denyCommand returns why a shell command is refused, or "". It looks at the
// first word of each command in a line; it is a courtesy layer, and the real
// guarantee for a read-only role is the sandbox's read-only worktree.
func denyCommand(cmd string) string {
	for _, seg := range shellSplitRE.Split(cmd, -1) {
		words := strings.Fields(seg)
		for len(words) > 0 && (envAssignRE.MatchString(words[0]) || words[0] == "env" || words[0] == "sudo" || words[0] == "command") {
			words = words[1:]
		}
		if len(words) == 0 {
			continue
		}
		switch first := filepath.Base(words[0]); first {
		case "gh", "glab", "ssh", "scp":
			return first + " reaches a remote service"
		case "cd", "pushd":
			if entersOutsideRoot(words[1:]) {
				return first + " leaves the repository for the whole disk or a home directory, where the commands after it would search everything; run them here with relative paths"
			}
		case "find", "du", "tree", "grep", "egrep", "fgrep", "rg", "ag", "ls":
			if searchesOutsideRepo(first, words[1:]) {
				return first + " searches the whole disk or the home directory; search inside the repository with relative paths, for example `find . -name NAME`. Runtime data files (config, databases) are not part of the repository and are not needed"
			}
		case "git":
			rest := words[1:]
			for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
				if (rest[0] == "-C" || rest[0] == "-c") && len(rest) > 1 {
					rest = rest[2:]
				} else {
					rest = rest[1:]
				}
			}
			if len(rest) > 0 {
				sub := rest[0]
				if gitWriteVerbs[sub] {
					return "git " + sub + " changes repository state; agentflow commits"
				}
				if sub == "branch" && len(rest) > 1 && !strings.HasPrefix(rest[1], "--list") && !strings.HasPrefix(rest[1], "--show-current") {
					return "git branch changes repository state; agentflow commits"
				}
			}
		}
	}
	return ""
}
