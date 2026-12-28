package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func TestATestThatIsTakenAwayAndPutBackNowhereIsFound(t *testing.T) {
	diff := `--- a/x_test.go
+++ b/x_test.go
-func TestGone(t *testing.T) {
-func TestMoved(t *testing.T) {
-func TestChanged(t *testing.T) { old() }
+func TestChanged(t *testing.T) { better() }
-func helperTest(t *testing.T) {
--- a/y.test.ts
-test('a loan ends', () => {
-  it("stays", async () => {
+  it("stays", async () => { more();
--- a/test_z.py
-def test_money():
+++ b/other_test.go
+func TestMoved(t *testing.T) {
 func TestUntouched(t *testing.T) {
`
	if got := droppedTests(diff); !slices.Equal(got, []string{"TestGone", "a loan ends", "test_money"}) {
		t.Fatalf("dropped = %q", got)
	}
}

func writesLoanTests(text string) func(*testing.T, runner.Request) error {
	return func(_ *testing.T, r runner.Request) error {
		return os.WriteFile(filepath.Join(r.Workdir, "loan_test.txt"), []byte(text), 0o644)
	}
}

func TestATaskThatDropsATestIsSentBack(t *testing.T) {
	c := newChainRun(t, nil, loanTask())
	writeFile(t, filepath.Join(c.repo, "loan_test.txt"), "func TestOld() {}\n")
	gitT(t, c.repo, "add", "-A")
	gitT(t, c.repo, "commit", "-q", "-m", "a test")
	c.script(1, reviewPass, writesLoanTests("func TestNew() {}\n"))
	c.script(1, reviewPass, writesLoanTests("func TestOld() {}\nfunc TestNew() {}\n"))
	c.run()
	c.waitComplete()
	calls := c.fake.CallsFor("worker")
	if len(calls) != 2 || !strings.Contains(calls[1].Prompt, "TestOld") {
		t.Fatalf("worker calls = %d, want a second one that names the dropped test", len(calls))
	}
}
