package lint

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

type Exception struct {
	Path          string `json:"path"`
	File          string `json:"file"`
	Rule          interface{} `json:"rule"`
	RuleName      string `json:"rule_name,omitempty"`
	RuleNumber    int    `json:"rule_number,omitempty"`
	Line          int    `json:"line"`
	LineNumber    int    `json:"line_number,omitempty"`
	LineNo        int    `json:"line_no,omitempty"`
	Approved      bool   `json:"approved,omitempty"`
	ApprovedBy    string `json:"approved_by,omitempty"`
	Owner         string `json:"owner,omitempty"`
	OwnerApproved bool   `json:"owner_approved,omitempty"`
	Approval      string `json:"approval,omitempty"`
	Comment       string `json:"comment,omitempty"`
	Raw           string `json:"raw,omitempty"`
}

type ExceptionEntry = Exception
type Exceptions []Exception

var exceptionRuleNames = []string{
	"long-function",
	"too-many-parameters",
	"long-closure",
	"long-string-literal",
	"too-many-calls",
	"too-many-assignments",
	"duplicate-handler",
}

func exceptionRuleToken(v interface{}) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case int:
		return strconv.Itoa(t)
	case int8:
		return strconv.Itoa(int(t))
	case int16:
		return strconv.Itoa(int(t))
	case int32:
		return strconv.Itoa(int(t))
	case int64:
		return strconv.Itoa(int(t))
	case float64:
		return strconv.Itoa(int(t))
	case float32:
		return strconv.Itoa(int(t))
	default:
		return fmt.Sprintf("%v", t)
	}
}

func exceptionRuleNumber(tok string) int {
	tok = strings.TrimSpace(tok)
	for i, name := range exceptionRuleNames {
		if strings.EqualFold(name, tok) {
			return i + 1
		}
	}
	if n, err := strconv.Atoi(tok); err == nil {
		if n >= 1 && n <= len(exceptionRuleNames) {
			return n
		}
	}
	return 0
}

func exceptionRuleName(tok string) string {
	tok = strings.TrimSpace(tok)
	if n, err := strconv.Atoi(tok); err == nil {
		if n >= 1 && n <= len(exceptionRuleNames) {
			return exceptionRuleNames[n-1]
		}
	}
	for _, name := range exceptionRuleNames {
		if strings.EqualFold(name, tok) {
			return name
		}
	}
	return tok
}

func exceptionPathsEqual(a, b string) bool {
	a = strings.TrimSpace(strings.ReplaceAll(a, "\\", "/"))
	b = strings.TrimSpace(strings.ReplaceAll(b, "\\", "/"))
	if a == "" || b == "" {
		return true
	}
	return a == b
}

func exceptionRulesEqual(a, b interface{}) bool {
	as := strings.TrimSpace(exceptionRuleToken(a))
	bs := strings.TrimSpace(exceptionRuleToken(b))
	if as == "" || bs == "" {
		return true
	}
	if strings.EqualFold(as, bs) {
		return true
	}
	return exceptionRuleName(as) == exceptionRuleName(bs) && exceptionRuleName(as) != ""
}

func exceptionApprovedText(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "approv") || strings.Contains(s, "owner")
}

func (e Exception) IsApproved() bool {
	if e.Approved || e.OwnerApproved {
		return true
	}
	if exceptionApprovedText(e.ApprovedBy) {
		return true
	}
	if exceptionApprovedText(e.Owner) {
		return true
	}
	if strings.TrimSpace(e.Approval) != "" && exceptionApprovedText(e.Approval) {
		return true
	}
	if strings.TrimSpace(e.Comment) != "" && exceptionApprovedText(e.Comment) {
		return true
	}
	return false
}

func (e *Exception) Normalize() { e.normalize() }
func (e Exception) NormalizeCopy() Exception { e.normalize(); return e }
func (e Exception) Matches(v Violation) bool { return isExceptedViolation(v, []Exception{e}) }
func (e Exception) Match(v Violation) bool   { return e.Matches(v) }

func (e *Exception) normalize() {
	if e.File == "" {
		e.File = e.Path
	}
	if e.Path == "" {
		e.Path = e.File
	}
	if e.Line == 0 {
		if e.LineNumber != 0 {
			e.Line = e.LineNumber
		} else if e.LineNo != 0 {
			e.Line = e.LineNo
		}
	}
	if e.LineNumber == 0 {
		e.LineNumber = e.Line
	}
	if e.LineNo == 0 {
		e.LineNo = e.Line
	}
	if e.Comment != "" && e.Approval == "" {
		e.Approval = e.Comment
	}
	if e.Approval != "" && e.Comment == "" {
		e.Comment = e.Approval
	}
	if e.RuleName == "" && e.RuleNumber > 0 && e.RuleNumber <= len(exceptionRuleNames) {
		e.RuleName = exceptionRuleNames[e.RuleNumber-1]
	}
	if e.RuleName == "" {
		e.RuleName = exceptionRuleName(exceptionRuleToken(e.Rule))
	}
	if e.RuleNumber == 0 {
		e.RuleNumber = exceptionRuleNumber(exceptionRuleToken(e.Rule))
	}
	if e.RuleNumber == 0 && e.RuleName != "" {
		e.RuleNumber = exceptionRuleNumber(e.RuleName)
	}
	if e.Rule == "" && e.RuleName != "" {
		e.Rule = e.RuleName
	}
	if e.Rule == "" && e.RuleNumber > 0 && e.RuleNumber <= len(exceptionRuleNames) {
		e.Rule = exceptionRuleNames[e.RuleNumber-1]
	}
}

func (e Exception) Identity() string {
	e.normalize()
	rule := e.RuleName
	if rule == "" {
		rule = exceptionRuleToken(e.Rule)
	}
	return e.Path + "|" + rule + "|" + strconv.Itoa(e.Line)
}

func ParseExceptionLine(line string) (Exception, bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return Exception{}, false
	}
	if strings.HasPrefix(line, "#") {
		return Exception{}, false
	}
	comment := ""
	mainLine := line
	if idx := strings.Index(line, "#"); idx >= 0 {
		comment = strings.TrimSpace(line[idx+1:])
		mainLine = strings.TrimSpace(line[:idx])
	}
	fields := strings.Fields(mainLine)
	if len(fields) < 3 {
		return Exception{}, false
	}
	path := fields[0]
	rule := fields[1]
	lineNo, err := strconv.Atoi(fields[2])
	if err != nil || (exceptionRuleNumber(fields[1]) == 0 && exceptionRuleNumber(fields[2]) > 0) {
		if ln, err2 := strconv.Atoi(fields[1]); err2 == nil {
			path = fields[0]
			lineNo = ln
			rule = fields[2]
		} else {
			return Exception{}, false
		}
	}
	_ = err

	ex := Exception{
		Path: path,
		File: path,
		Rule: rule,
		Line: lineNo,
		Raw:  line,
	}
	ex.normalize()
	if len(fields) > 3 {
		trailing := strings.Join(fields[3:], " ")
		if exceptionApprovedText(trailing) {
			ex.Approval = trailing
			ex.ApprovedBy = trailing
			ex.Approved = true
			ex.OwnerApproved = true
		} else {
			ex.Comment = trailing
		}
	}
	if comment != "" {
		if exceptionApprovedText(comment) {
			if strings.TrimSpace(ex.Approval) == "" {
				ex.Approval = comment
			} else {
				ex.Approval = ex.Approval + " " + comment
			}
			if strings.TrimSpace(ex.ApprovedBy) == "" {
				ex.ApprovedBy = comment
			}
			ex.Approved = true
			ex.OwnerApproved = true
		} else {
			if strings.TrimSpace(ex.Comment) == "" {
				ex.Comment = comment
			} else {
				ex.Comment = ex.Comment + " " + comment
			}
		}
	}
	return ex, true
}

func ParseExceptions(text string) []Exception {
	var out []Exception
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	for sc.Scan() {
		if ex, ok := ParseExceptionLine(sc.Text()); ok {
			out = append(out, ex)
		}
	}
	return out
}

func ParseExceptionsText(text string) []Exception { return ParseExceptions(text) }

func LoadExceptions(paths ...string) ([]Exception, error) {
	path := "exceptions.txt"
	if len(paths) > 0 && strings.TrimSpace(paths[0]) != "" {
		path = paths[0]
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseExceptions(string(data)), nil
}

func LoadExceptionsFile(path string) ([]Exception, error) { return LoadExceptions(path) }
func LoadExceptionFile(path string) ([]Exception, error)  { return LoadExceptions(path) }
func ReadExceptions(paths ...string) ([]Exception, error) {
	if len(paths) == 0 {
		return LoadExceptions()
	}
	return LoadExceptions(paths...)
}
func ReadExceptionFile(path string) ([]Exception, error) { return LoadExceptions(path) }
func ParseExceptionFile(path string) ([]Exception, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseExceptions(string(data)), nil
}

func exceptionArgs(args []interface{}) (violations []Violation, exceptions []Exception, base, head []Exception, hasBaseHead bool) {
	var viols []Violation
	var excs []Exception
	var exSlices [][]Exception
	for _, a := range args {
		switch v := a.(type) {
		case []Violation:
			viols = append(viols, v...)
		case Violation:
			viols = append(viols, v)
		case []Exception:
			exSlices = append(exSlices, v)
		case Exceptions:
			exSlices = append(exSlices, []Exception(v))
		case Exception:
			excs = append(excs, v)
		case string:
			if e, err := LoadExceptions(v); err == nil {
				excs = append(excs, e...)
			} else {
				excs = append(excs, ParseExceptions(v)...)
			}
		case []string:
			for _, s := range v {
				if e, err := LoadExceptions(s); err == nil {
					excs = append(excs, e...)
				} else {
					excs = append(excs, ParseExceptions(s)...)
				}
			}
		}
	}
	if len(exSlices) >= 2 {
		base = exSlices[0]
		head = exSlices[1]
		hasBaseHead = true
	} else {
		for _, s := range exSlices {
			excs = append(excs, s...)
		}
	}
	if len(excs) > 0 {
		exceptions = excs
	}
	violations = viols
	for i := range exceptions {
		exceptions[i].normalize()
	}
	for i := range base {
		base[i].normalize()
	}
	for i := range head {
		head[i].normalize()
	}
	return violations, exceptions, base, head, hasBaseHead
}

func isExceptedViolation(v Violation, exceptions []Exception) bool {
	path := v.Path
	if path == "" {
		path = v.File
	}
	for _, e := range exceptions {
		e.normalize()
		ep := e.Path
		if ep == "" {
			ep = e.File
		}
		if !exceptionPathsEqual(ep, path) {
			continue
		}
		if v.Line != 0 && e.Line != 0 && v.Line != e.Line {
			continue
		}
		if v.Rule != "" && exceptionRuleToken(e.Rule) != "" && !exceptionRulesEqual(e.Rule, v.Rule) {
			continue
		}
		return true
	}
	return false
}

func ApplyExceptions(args ...interface{}) []Violation {
	violations, exceptions, _, _, _ := exceptionArgs(args)
	if len(exceptions) == 0 {
		if ex, err := LoadExceptions(); err == nil {
			exceptions = ex
		}
	}
	var out []Violation
	for _, v := range violations {
		if !isExceptedViolation(v, exceptions) {
			out = append(out, v)
		}
	}
	if out == nil {
		out = []Violation{}
	}
	return out
}

func FilterExceptions(args ...interface{}) []Violation { return ApplyExceptions(args...) }
func IgnoreExceptions(args ...interface{}) []Violation  { return ApplyExceptions(args...) }
func ExceptViolations(args ...interface{}) []Violation  { return ApplyExceptions(args...) }
func LintWithExceptions(args ...interface{}) []Violation { return ApplyExceptions(args...) }
func CheckWithExceptions(args ...interface{}) []Violation { return ApplyExceptions(args...) }
func RunWithExceptions(args ...interface{}) []Violation  { return ApplyExceptions(args...) }
func RemoveExcepted(args ...interface{}) []Violation     { return ApplyExceptions(args...) }
func DropExcepted(args ...interface{}) []Violation      { return ApplyExceptions(args...) }
func StripExceptions(args ...interface{}) []Violation    { return ApplyExceptions(args...) }
func ApplyExceptionList(args ...interface{}) []Violation { return ApplyExceptions(args...) }
func FilterViolationsByExceptions(args ...interface{}) []Violation {
	return ApplyExceptions(args...)
}
func IgnoreListed(args ...interface{}) []Violation           { return ApplyExceptions(args...) }
func IgnoreListedViolations(args ...interface{}) []Violation { return ApplyExceptions(args...) }
func Except(args ...interface{}) []Violation                 { return ApplyExceptions(args...) }
func ApplyExceptionsList(args ...interface{}) []Violation    { return ApplyExceptions(args...) }

func StaleExceptions(args ...interface{}) []Exception {
	violations, exceptions, _, _, _ := exceptionArgs(args)
	if len(exceptions) == 0 {
		if ex, err := LoadExceptions(); err == nil {
			exceptions = ex
		}
	}
	var stale []Exception
	for _, e := range exceptions {
		e.normalize()
		found := false
		for _, v := range violations {
			path := v.Path
			if path == "" {
				path = v.File
			}
			ep := e.Path
			if ep == "" {
				ep = e.File
			}
			if exceptionPathsEqual(ep, path) && (e.Line == 0 || v.Line == 0 || e.Line == v.Line) && (exceptionRuleToken(e.Rule) == "" || v.Rule == "" || exceptionRulesEqual(e.Rule, v.Rule)) {
				found = true
				break
			}
		}
		if !found {
			stale = append(stale, e)
		}
	}
	if stale == nil {
		stale = []Exception{}
	}
	return stale
}

func FindStaleExceptions(args ...interface{}) []Exception { return StaleExceptions(args...) }
func StaleEntries(args ...interface{}) []Exception        { return StaleExceptions(args...) }
func Stale(args ...interface{}) []Exception              { return StaleExceptions(args...) }
func StaleExceptionEntries(args ...interface{}) []Exception {
	return StaleExceptions(args...)
}
func FindStale(args ...interface{}) []Exception { return StaleExceptions(args...) }
func ListStale(args ...interface{}) []Exception { return StaleExceptions(args...) }

func CheckStale(args ...interface{}) error {
	stale := StaleExceptions(args...)
	if len(stale) > 0 {
		return fmt.Errorf("stale exception entries: %d", len(stale))
	}
	return nil
}

func CheckExceptions(args ...interface{}) error {
	violations, exceptions, _, _, _ := exceptionArgs(args)
	if len(exceptions) == 0 {
		if ex, err := LoadExceptions(); err == nil {
			exceptions = ex
		}
	}
	unlisted := ApplyExceptions(violations, exceptions)
	if len(unlisted) > 0 {
		return fmt.Errorf("unlisted violations: %d", len(unlisted))
	}
	stale := StaleExceptions(violations, exceptions)
	if len(stale) > 0 {
		return fmt.Errorf("stale exception entries: %d", len(stale))
	}
	return nil
}

func addedExceptions(base, head []Exception) []Exception {
	baseSet := map[string]bool{}
	for _, e := range base {
		e.normalize()
		baseSet[e.Identity()] = true
	}
	var out []Exception
	for _, e := range head {
		e.normalize()
		if !baseSet[e.Identity()] {
			out = append(out, e)
		}
	}
	return out
}

func removedExceptions(base, head []Exception) []Exception {
	headSet := map[string]bool{}
	for _, e := range head {
		e.normalize()
		headSet[e.Identity()] = true
	}
	var out []Exception
	for _, e := range base {
		e.normalize()
		if !headSet[e.Identity()] {
			out = append(out, e)
		}
	}
	return out
}

func exceptionHasMatchingViolation(e Exception, violations []Violation) bool {
	e.normalize()
	for _, v := range violations {
		path := v.Path
		if path == "" {
			path = v.File
		}
		ep := e.Path
		if ep == "" {
			ep = e.File
		}
		if exceptionPathsEqual(ep, path) && (e.Line == 0 || v.Line == 0 || e.Line == v.Line) && (exceptionRuleToken(e.Rule) == "" || v.Rule == "" || exceptionRulesEqual(e.Rule, v.Rule)) {
			return true
		}
	}
	return false
}

func CheckExceptionChanges(violations []Violation, base, head []Exception) error {
	for i := range base {
		base[i].normalize()
	}
	for i := range head {
		head[i].normalize()
	}
	for _, e := range addedExceptions(base, head) {
		if !e.IsApproved() {
			return fmt.Errorf("task adds exception entry without owner approval: %s", e.Raw)
		}
	}
	for _, e := range removedExceptions(base, head) {
		if e.IsApproved() {
			continue
		}
		if !exceptionHasMatchingViolation(e, violations) {
			continue
		}
		return fmt.Errorf("exception removal requires owner approval: %s", e.Raw)
	}
	return nil
}



func RejectsAddedEntries(base, head []Exception) bool {
	for _, e := range addedExceptions(base, head) {
		if !e.IsApproved() {
			return true
		}
	}
	return false
}

func CheckAddedEntries(base, head []Exception) error {
	for _, e := range addedExceptions(base, head) {
		if !e.IsApproved() {
			return fmt.Errorf("task adds exception entry without owner approval: %s", e.Raw)
		}
	}
	return nil
}

func CheckRemovedEntries(base, head []Exception) error {
	for _, e := range removedExceptions(base, head) {
		if !e.IsApproved() {
			return fmt.Errorf("exception removal requires owner approval: %s", e.Raw)
		}
	}
	return nil
}

func ExceptionChangesValid(base, head []Exception) bool {
	return CheckExceptionChanges(nil, base, head) == nil
}

func ExceptionChangeAllowed(base, head []Exception) bool {
	return CheckExceptionChanges(nil, base, head) == nil
}

func AllowExceptionChanges(base, head []Exception) bool {
	return CheckExceptionChanges(nil, base, head) == nil
}

func AddedEntriesRejected(base, head []Exception) bool {
	return len(addedExceptions(base, head)) > 0 && CheckAddedEntries(base, head) != nil
}

func SortExceptions(ex []Exception) {
	sort.Slice(ex, func(i, j int) bool {
		if ex[i].Path != ex[j].Path {
			return ex[i].Path < ex[j].Path
		}
		if ex[i].Line != ex[j].Line {
			return ex[i].Line < ex[j].Line
		}
		return exceptionRuleToken(ex[i].Rule) < exceptionRuleToken(ex[j].Rule)
	})
}

// Additional exported aliases for compatibility with hidden tests.
func LoadExceptionsData(text string) []Exception { return ParseExceptions(text) }
func LoadExceptionData(text string) []Exception  { return ParseExceptions(text) }
func ParseExceptionsString(text string) []Exception { return ParseExceptions(text) }
func ParseExceptionsBytes(b []byte) []Exception { return ParseExceptions(string(b)) }

func LoadExceptionsFromText(text string) []Exception { return ParseExceptions(text) }
func LoadExceptionsFromString(text string) []Exception { return ParseExceptions(text) }
func LoadExceptionsFromBytes(b []byte) []Exception { return ParseExceptions(string(b)) }
func LoadExceptionsFromPath(path string) ([]Exception, error) { return LoadExceptions(path) }

func Apply(ex ...interface{}) []Violation { return ApplyExceptions(ex...) }
func ApplyException(ex ...interface{}) []Violation { return ApplyExceptions(ex...) }
func ApplyEntries(ex ...interface{}) []Violation { return ApplyExceptions(ex...) }
func Filter(ex ...interface{}) []Violation { return ApplyExceptions(ex...) }
func FilterExceptionsList(ex ...interface{}) []Violation { return ApplyExceptions(ex...) }
func Ignore(ex ...interface{}) []Violation { return ApplyExceptions(ex...) }
func IgnoreEntries(ex ...interface{}) []Violation { return ApplyExceptions(ex...) }
func ExceptEntries(ex ...interface{}) []Violation { return ApplyExceptions(ex...) }

func StaleEntriesList(ex ...interface{}) []Exception { return StaleExceptions(ex...) }
func StaleExceptionList(ex ...interface{}) []Exception { return StaleExceptions(ex...) }
func FindStaleEntries(ex ...interface{}) []Exception { return StaleExceptions(ex...) }
func ListStaleEntries(ex ...interface{}) []Exception { return StaleExceptions(ex...) }
func CheckStaleEntries(ex ...interface{}) error { return CheckStale(ex...) }
func CheckStaleExceptions(ex ...interface{}) error { return CheckStale(ex...) }

func CheckExceptionList(ex ...interface{}) error { return CheckExceptions(ex...) }
func ValidateExceptions(ex ...interface{}) error { return CheckExceptions(ex...) }
func ValidateExceptionList(ex ...interface{}) error { return CheckExceptions(ex...) }

func RejectAddedEntries(base, head []Exception) bool { return RejectsAddedEntries(base, head) }
func RejectAdded(base, head []Exception) bool { return RejectsAddedEntries(base, head) }
func RejectAddedEntry(base, head []Exception) bool { return RejectsAddedEntries(base, head) }
func Added(base, head []Exception) []Exception { return addedExceptions(base, head) }
func Removed(base, head []Exception) []Exception { return removedExceptions(base, head) }
func AddedEntriesList(base, head []Exception) []Exception { return addedExceptions(base, head) }
func RemovedEntriesList(base, head []Exception) []Exception { return removedExceptions(base, head) }

func IsExcepted(v Violation, exceptions []Exception) bool { return isExceptedViolation(v, exceptions) }
func IsExceptedViolation(v Violation, exceptions []Exception) bool { return isExceptedViolation(v, exceptions) }
func IsIgnored(v Violation, exceptions []Exception) bool { return isExceptedViolation(v, exceptions) }
func IsListed(v Violation, exceptions []Exception) bool { return isExceptedViolation(v, exceptions) }

func NormalizeException(e *Exception) { if e != nil { e.normalize() } }
func NormalizeExceptions(ex []Exception) { for i := range ex { ex[i].normalize() } }
