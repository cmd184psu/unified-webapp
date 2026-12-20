package lint

import (
	"os"
	"sort"
	"testing"
)

// referenceRuleNames is the full set of rule names reported by LintDiff, used
// for per-rule count logging.
var referenceRuleNames = []string{
	"long-function", "too-many-parameters", "long-closure", "long-string-literal",
	"too-many-calls", "too-many-assignments", "exported-alias", "variadic-any-params",
	"test-harness-global", "affix-literal-lists", "multi-shape-retry",
	"alert-confirm-prompt", "checkbox", "two-word-button-label", "1000-line-file",
	"style-attribute", "single-call-wrapper", "call-chains", "nested-ternary",
	"reduce", "closure-as-argument", "package-global-assignment", "lock-discipline",
	"duplicate-handler", "unchecked",
}

// expectedReferenceFindings lists the exact residual lint findings (path:line:rule)
// for efforts 119 and 120, so any unlisted noise fails the test.
var expectedReferenceFindings = map[string][]string{
	"118": {},
	"119": {
		"internal/agentflow/api/seats_managed.go:119:long-function",
		"internal/agentflow/api/seats_managed.go:383:long-function",
		"internal/agentflow/api/seats_managed.go:745:long-function",
		"internal/agentflow/api/seats_managed.go:782:long-closure",
		"internal/agentflow/api/seats_managed.go:798:long-closure",
		"internal/agentflow/api/seats_managed.go:383:too-many-calls",
		"internal/agentflow/api/seats_managed.go:119:too-many-assignments",
		"internal/agentflow/api/seats_managed.go:245:too-many-assignments",
		"internal/agentflow/api/seats_managed.go:383:too-many-assignments",
		"internal/agentflow/api/seats_managed.go:521:too-many-assignments",
		"internal/agentflow/api/seats_managed.go:245:variadic-any-params",
		"internal/agentflow/api/seats_managed.go:328:variadic-any-params",
		"internal/agentflow/api/seats_managed.go:357:variadic-any-params",
		"internal/agentflow/api/seats_managed.go:383:variadic-any-params",
		"internal/agentflow/api/seats_managed.go:463:variadic-any-params",
		"internal/agentflow/api/seats_managed.go:521:variadic-any-params",
		"internal/agentflow/api/seats_managed.go:565:variadic-any-params",
		"internal/agentflow/api/seats_managed.go:591:variadic-any-params",
		"internal/agentflow/api/seats_managed.go:683:variadic-any-params",
		"internal/agentflow/api/seats_managed.go:745:variadic-any-params",
		"internal/agentflow/api/seats_managed.go:782:closure-as-argument",
		"internal/agentflow/api/seats_managed.go:44:lock-discipline",
		"internal/agentflow/api/seats_managed_api_test.go:52:long-function",
		"internal/agentflow/api/seats_managed_api_test.go:52:too-many-calls",
		"internal/agentflow/api/seats_managed_api_test.go:52:too-many-assignments",
		"internal/agentflow/api/seats_managed_api_test.go:23:closure-as-argument",
		"internal/agentflow/api/seats_managed_test.go:12:too-many-calls",
		"internal/agentflow/api/seats_managed_test.go:45:too-many-calls",
		"internal/agentflow/api/seats_managed_test.go:75:too-many-calls",
		"internal/agentflow/build.go:272:long-closure",
		"internal/agentflow/build.go:287:long-closure",
		"internal/agentflow/build_test.go:281:too-many-calls",
		"internal/agentflow/build_test.go:342:too-many-calls",
		"internal/agentflow/build_test.go:281:too-many-assignments",
		"internal/agentflow/build_test.go:306:closure-as-argument",
		"internal/agentflow/store/migrate.go:1:1000-line-file",
		"internal/agentflow/store/seats.go:73:long-closure",
		"internal/agentflow/store/seats.go:127:long-closure",
		"internal/agentflow/store/seats.go:150:long-closure",
		"internal/agentflow/store/seats.go:55:variadic-any-params",
		"internal/agentflow/store/seats.go:73:closure-as-argument",
		"internal/agentflow/store/seats_test.go:8:long-function",
		"internal/agentflow/store/seats_test.go:8:too-many-calls",
		"internal/agentflow/store/seats_test.go:75:too-many-calls",
		"internal/agentflow/store/seats_test.go:8:too-many-assignments",
		"web/agentflow/js/activity.test.ts:37:long-closure",
		"web/agentflow/js/activity.test.ts:70:long-closure",
		"web/agentflow/js/activity.test.ts:76:long-closure",
		"web/agentflow/js/activity.test.ts:37:closure-as-argument",
		"web/agentflow/js/activity.ts:57:nested-ternary",
		"web/agentflow/js/activity.ts:57:closure-as-argument",
		"web/agentflow/js/api.ts:1:1000-line-file",
		"web/agentflow/js/overview.test.ts:321:long-closure",
		"web/agentflow/js/overview.test.ts:335:long-closure",
		"web/agentflow/js/overview.test.ts:321:closure-as-argument",
		"web/agentflow/js/overview.ts:276:long-closure",
		"web/agentflow/js/overview.ts:276:nested-ternary",
		"web/agentflow/js/overview.ts:276:closure-as-argument",
		"web/agentflow/js/seatspage.test.ts:130:long-closure",
		"web/agentflow/js/seatspage.test.ts:174:long-closure",
		"web/agentflow/js/seatspage.test.ts:196:long-closure",
		"web/agentflow/js/seatspage.test.ts:130:closure-as-argument",
		"web/agentflow/js/seatspage.ts:258:too-many-parameters",
		"web/agentflow/js/seatspage.ts:315:too-many-parameters",
		"web/agentflow/js/seatspage.ts:199:too-many-calls",
		"web/agentflow/js/seatspage.ts:199:too-many-assignments",
		"web/agentflow/js/seatspage.ts:23:exported-alias",
		"web/agentflow/js/seatspage.ts:23:nested-ternary",
		"web/agentflow/js/seatspage.ts:190:closure-as-argument",
		"web/agentflow/js/seatspage.ts:166:lock-discipline",
		"web/agentflow/js/seatsterminals.test.ts:162:long-closure",
		"web/agentflow/js/seatsterminals.test.ts:169:long-closure",
		"web/agentflow/js/seatsterminals.test.ts:162:closure-as-argument",
		"web/agentflow/js/seatsterminals.ts:109:exported-alias",
		"web/agentflow/js/seatsterminals.ts:109:closure-as-argument",
		"web/agentflow/style.css:1:1000-line-file",
		"web/agentflow/style.css:1359:style-attribute",
	},
	"120": {
		"internal/agentflow/engine/acceptance.go:231:long-string-literal",
		"internal/agentflow/engine/acceptance.go:233:long-string-literal",
		"internal/agentflow/engine/attempt_test.go:453:long-function",
		"internal/agentflow/engine/attempt_test.go:554:long-function",
		"internal/agentflow/engine/attempt_test.go:497:long-closure",
		"internal/agentflow/engine/attempt_test.go:505:long-closure",
		"internal/agentflow/engine/attempt_test.go:513:long-closure",
		"internal/agentflow/engine/attempt_test.go:526:long-closure",
		"internal/agentflow/engine/attempt_test.go:596:long-closure",
		"internal/agentflow/engine/attempt_test.go:604:long-closure",
		"internal/agentflow/engine/attempt_test.go:618:long-closure",
		"internal/agentflow/engine/attempt_test.go:453:too-many-calls",
		"internal/agentflow/engine/attempt_test.go:554:too-many-calls",
		"internal/agentflow/engine/attempt_test.go:453:too-many-assignments",
		"internal/agentflow/engine/attempt_test.go:554:too-many-assignments",
		"internal/agentflow/engine/attempt_test.go:456:closure-as-argument",
		"internal/agentflow/engine/attention.go:24:too-many-assignments",
		"internal/agentflow/engine/attention_test.go:59:long-function",
		"internal/agentflow/engine/attention_test.go:251:long-function",
		"internal/agentflow/engine/attention_test.go:251:too-many-calls",
		"internal/agentflow/engine/attention_test.go:251:too-many-assignments",
		"internal/agentflow/engine/clean.go:26:long-function",
		"internal/agentflow/engine/clean.go:26:too-many-calls",
		"internal/agentflow/engine/clean.go:26:too-many-assignments",
		"internal/agentflow/engine/clean.go:26:variadic-any-params",
		"internal/agentflow/engine/clean.go:26:package-global-assignment",
		"internal/agentflow/engine/clean_added_lines_test.go:25:long-closure",
		"internal/agentflow/engine/clean_added_lines_test.go:61:long-closure",
		"internal/agentflow/engine/clean_added_lines_test.go:78:too-many-calls",
		"internal/agentflow/engine/clean_added_lines_test.go:25:closure-as-argument",
		"internal/agentflow/engine/clean_test.go:335:long-function",
		"internal/agentflow/engine/clean_test.go:335:too-many-calls",
		"internal/agentflow/engine/clean_test.go:335:too-many-assignments",
		"internal/agentflow/engine/compile.go:650:long-closure",
		"internal/agentflow/engine/compile.go:659:long-closure",
		"internal/agentflow/engine/compile.go:672:long-closure",
		"internal/agentflow/engine/compile.go:694:long-closure",
		"internal/agentflow/engine/compile.go:694:closure-as-argument",
		"internal/agentflow/engine/dispatch.go:723:long-closure",
		"internal/agentflow/engine/plan_test.go:811:long-function",
		"internal/agentflow/engine/plan_test.go:1198:long-function",
		"internal/agentflow/engine/plan_test.go:760:long-closure",
		"internal/agentflow/engine/plan_test.go:1248:long-closure",
		"internal/agentflow/engine/plan_test.go:1198:too-many-calls",
		"internal/agentflow/engine/plan_test.go:1:1000-line-file",
		"internal/agentflow/engine/release.go:658:long-closure",
		"internal/agentflow/engine/release.go:732:long-closure",
		"internal/agentflow/engine/release.go:814:long-closure",
		"internal/agentflow/engine/release.go:822:long-closure",
		"internal/agentflow/engine/release.go:877:long-closure",
		"internal/agentflow/engine/release.go:591:too-many-calls",
		"internal/agentflow/engine/release.go:729:too-many-calls",
		"internal/agentflow/engine/release.go:701:single-call-wrapper",
		"internal/agentflow/engine/stages.go:446:long-closure",
		"internal/agentflow/engine/stages.go:345:long-string-literal",
		"internal/agentflow/engine/stages.go:415:long-string-literal",
		"internal/agentflow/lint/css.go:91:long-function",
		"internal/agentflow/lint/css.go:112:long-closure",
		"internal/agentflow/lint/css.go:132:long-closure",
		"internal/agentflow/lint/css.go:35:single-call-wrapper",
		"internal/agentflow/lint/css.go:38:single-call-wrapper",
		"internal/agentflow/lint/css.go:41:single-call-wrapper",
		"internal/agentflow/lint/css.go:44:single-call-wrapper",
		"internal/agentflow/lint/css.go:47:single-call-wrapper",
		"internal/agentflow/lint/css.go:50:single-call-wrapper",
		"internal/agentflow/lint/css.go:53:single-call-wrapper",
		"internal/agentflow/lint/css.go:56:single-call-wrapper",
		"internal/agentflow/lint/css.go:59:single-call-wrapper",
		"internal/agentflow/lint/css.go:62:single-call-wrapper",
		"internal/agentflow/lint/css.go:66:single-call-wrapper",
		"internal/agentflow/lint/css.go:69:single-call-wrapper",
		"internal/agentflow/lint/css.go:72:single-call-wrapper",
		"internal/agentflow/lint/css.go:75:single-call-wrapper",
		"internal/agentflow/lint/css.go:184:single-call-wrapper",
		"internal/agentflow/lint/css.go:198:single-call-wrapper",
		"internal/agentflow/lint/css.go:199:single-call-wrapper",
		"internal/agentflow/lint/css.go:200:single-call-wrapper",
		"internal/agentflow/lint/css.go:202:single-call-wrapper",
		"internal/agentflow/lint/css.go:203:single-call-wrapper",
		"internal/agentflow/lint/css.go:204:single-call-wrapper",
		"internal/agentflow/lint/css.go:205:single-call-wrapper",
		"internal/agentflow/lint/css.go:221:single-call-wrapper",
		"internal/agentflow/lint/css.go:222:single-call-wrapper",
		"internal/agentflow/lint/css.go:223:single-call-wrapper",
		"internal/agentflow/lint/css.go:224:single-call-wrapper",
		"internal/agentflow/lint/css.go:225:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:203:long-function",
		"internal/agentflow/lint/exceptions.go:203:too-many-assignments",
		"internal/agentflow/lint/exceptions.go:320:too-many-assignments",
		"internal/agentflow/lint/exceptions.go:402:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:421:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:422:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:423:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:424:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:425:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:426:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:427:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:428:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:429:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:430:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:431:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:434:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:435:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:436:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:437:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:439:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:474:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:475:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:476:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:477:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:480:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:481:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:483:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:491:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:541:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:559:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:560:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:561:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:629:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:630:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:631:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:632:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:633:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:634:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:635:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:636:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:638:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:639:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:640:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:641:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:642:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:643:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:645:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:646:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:647:variadic-any-params",
		"internal/agentflow/lint/exceptions.go:143:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:144:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:146:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:289:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:303:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:304:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:311:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:590:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:594:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:598:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:619:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:620:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:621:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:624:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:625:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:627:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:649:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:650:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:651:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:652:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:653:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:654:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:655:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:657:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:658:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:659:single-call-wrapper",
		"internal/agentflow/lint/exceptions.go:660:single-call-wrapper",
		"internal/agentflow/lint/go.go:46:long-function",
		"internal/agentflow/lint/go.go:232:long-function",
		"internal/agentflow/lint/go.go:328:long-function",
		"internal/agentflow/lint/go.go:65:long-closure",
		"internal/agentflow/lint/go.go:82:long-closure",
		"internal/agentflow/lint/go.go:106:long-closure",
		"internal/agentflow/lint/go.go:127:long-closure",
		"internal/agentflow/lint/go.go:335:long-closure",
		"internal/agentflow/lint/go.go:357:long-closure",
		"internal/agentflow/lint/go.go:171:too-many-calls",
		"internal/agentflow/lint/go.go:232:too-many-calls",
		"internal/agentflow/lint/go.go:171:too-many-assignments",
		"internal/agentflow/lint/go.go:232:too-many-assignments",
		"internal/agentflow/lint/go.go:27:single-call-wrapper",
		"internal/agentflow/lint/go.go:30:single-call-wrapper",
		"internal/agentflow/lint/go.go:33:single-call-wrapper",
		"internal/agentflow/lint/go.go:36:single-call-wrapper",
		"internal/agentflow/lint/go.go:39:single-call-wrapper",
		"internal/agentflow/lint/lint.go:15:long-function",
		"internal/agentflow/lint/lint.go:26:long-closure",
		"internal/agentflow/lint/lint.go:15:too-many-calls",
		"internal/agentflow/lint/lint.go:15:too-many-assignments",
		"internal/agentflow/lint/lint.go:188:single-call-wrapper",
		"internal/agentflow/lint/lint.go:189:single-call-wrapper",
		"internal/agentflow/lint/lint.go:190:single-call-wrapper",
		"internal/agentflow/lint/lint.go:180:package-global-assignment",
		"internal/agentflow/lint/rules.go:584:long-function",
		"internal/agentflow/lint/rules.go:518:too-many-parameters",
		"internal/agentflow/lint/rules.go:584:too-many-calls",
		"internal/agentflow/lint/rules.go:584:too-many-assignments",
		"internal/agentflow/lint/rules.go:486:single-call-wrapper",
		"internal/agentflow/lint/spike_test.go:72:long-function",
		"internal/agentflow/lint/spike_test.go:77:long-closure",
		"internal/agentflow/lint/spike_test.go:113:long-closure",
		"internal/agentflow/lint/spike_test.go:77:closure-as-argument",
		"internal/agentflow/lint/ts.go:97:long-function",
		"internal/agentflow/lint/ts.go:114:long-closure",
		"internal/agentflow/lint/ts.go:246:long-closure",
		"internal/agentflow/lint/ts.go:63:single-call-wrapper",
		"internal/agentflow/lint/ts.go:73:single-call-wrapper",
		"internal/agentflow/lint/ts.go:83:single-call-wrapper",
		"internal/agentflow/lint/ts.go:88:single-call-wrapper",
		"internal/agentflow/store/migrate.go:1:1000-line-file",
		"internal/agentflow/store/queues.go:95:long-string-literal",
	},
}

func violationKey(v Violation) string {
	p := v.Path
	if p == "" {
		p = v.File
	}
	return p + ":" + itoa(v.Line) + ":" + v.Rule
}

func runReferenceCount(t *testing.T, env, effort string) {
	violations := referenceViolations(t, env)
	logReferenceCounts(t, effort, violations)
	expected, ok := expectedReferenceFindings[effort]
	if !ok {
		return
	}
	compareReferenceFindings(t, effort, violations, expected)
}

// referenceViolations reads the diff file named by env and lints it.
func referenceViolations(t *testing.T, env string) []Violation {
	path := os.Getenv(env)
	if path == "" {
		t.Skipf("no diff file provided via %s", env)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("cannot read %s: %v", path, err)
	}
	return LintDiff(string(data))
}

// logReferenceCounts logs the total and per-rule counts for one effort.
func logReferenceCounts(t *testing.T, effort string, violations []Violation) {
	counts := map[string]int{}
	for _, v := range violations {
		counts[v.Rule]++
	}
	t.Logf("effort %s: total violations=%d", effort, len(violations))
	for _, name := range referenceRuleNames {
		t.Logf("effort %s rule %s: %d", effort, name, counts[name])
	}
}

// compareReferenceFindings fails unless the sorted findings equal expected.
func compareReferenceFindings(t *testing.T, effort string, violations []Violation, expected []string) {
	got := violationKeys(violations)
	sort.Strings(got)
	want := append([]string(nil), expected...)
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("effort %s: got %d findings, want %d", effort, len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("effort %s: finding mismatch at %d: got %q want %q", effort, i, got[i], want[i])
		}
	}
}

func violationKeys(violations []Violation) []string {
	got := make([]string, 0, len(violations))
	for _, v := range violations {
		got = append(got, violationKey(v))
	}
	return got
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

func TestReferenceCounts(t *testing.T) {
	efforts := []struct {
		env    string
		effort string
	}{
		{"LINT_REFERENCE_DIFF_118", "118"},
		{"LINT_REFERENCE_DIFF_119", "119"},
		{"LINT_REFERENCE_DIFF_120", "120"},
	}
	for _, e := range efforts {
		runReferenceCount(t, e.env, e.effort)
	}
}
