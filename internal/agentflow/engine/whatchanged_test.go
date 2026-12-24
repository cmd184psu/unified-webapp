package engine

import (
	"context"
	"strings"
	"testing"
)

// The work reviewer is told how to see only what changed, from the commit the group started from. Without it
// a reviewer looks for that by itself, one slow request after the other.
func TestTheWorkReviewerIsToldHowToSeeTheChanges(t *testing.T) {
	c := newGroupRun(t, groupDefs())
	c.work(3, goodWriters().write)
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	calls := c.fake.CallsFor("reviewer")
	if len(calls) == 0 {
		t.Fatal("no work review")
	}
	_, rest, found := strings.Cut(calls[0].Prompt, "`git diff ")
	command, _, _ := strings.Cut(rest, "`")
	base, files, named := strings.Cut(command, " -- ")
	if !found || !named {
		t.Fatalf("the request does not name the command (%q)", command)
	}
	ef, err := c.st.GetEffort(context.Background(), c.effort)
	if err != nil {
		t.Fatal(err)
	}
	args := append([]string{"diff", "--name-only", base, ef.IntegrationBranch, "--"}, strings.Fields(files)...)
	if got := strings.Join(strings.Fields(gitT(t, c.repo, args...)), " "); got != "a.txt b.txt group_test.txt" {
		t.Errorf("%s shows %q", command, got)
	}
}
