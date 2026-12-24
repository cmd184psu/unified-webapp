package model

import (
	"reflect"
	"strings"
	"testing"
)

func part(key, cluster, kind string, files, waits []string) TaskDef {
	return TaskDef{Key: key, Title: "Write " + key, Prompt: "Build " + key + ".", Acceptance: []string{key + ": works"}, FilesTouched: files, DependsOn: waits, Cluster: cluster, Part: kind}
}

func byKeyOf(defs []TaskDef) map[string]TaskDef {
	out := map[string]TaskDef{}
	for _, d := range defs {
		out[d.Key] = d
	}
	return out
}

func wantWaits(t *testing.T, d TaskDef, want ...string) {
	t.Helper()
	if len(want) == 0 && len(d.DependsOn) == 0 {
		return
	}
	if !reflect.DeepEqual(d.DependsOn, want) {
		t.Errorf("%s waits for %v, want %v", d.Key, d.DependsOn, want)
	}
}

// The files of a group wait only for its setup task, and one more task closes the group (C3, C6, C9).
func TestFormClustersLetsTheFilesBeWrittenTogether(t *testing.T) {
	defs := FormClusters([]TaskDef{
		part("T1", "loans", PartSetup, []string{"loans.go", "members.go", "loans_test.go"}, nil),
		part("T2", "loans", PartFile, []string{"loans.go"}, []string{"T1", "T3"}),
		part("T3", "loans", PartFile, []string{"members.go"}, nil),
		part("T4", "", "", []string{"main.go"}, []string{"T2"}),
	})
	got := byKeyOf(defs)
	wantWaits(t, got["T1"])
	wantWaits(t, got["T2"], "T1")
	wantWaits(t, got["T3"], "T1")
	wantWaits(t, got["T4"], "loans")
	closing := got["loans"]
	if !closing.ClosesCluster() || closing.JoinsCluster() {
		t.Fatalf("no closing task: %+v", closing)
	}
	wantWaits(t, closing, "T1", "T2", "T3")
	if want := []string{"loans.go", "members.go", "loans_test.go"}; !reflect.DeepEqual(closing.FilesTouched, want) {
		t.Errorf("closing files = %v, want %v", closing.FilesTouched, want)
	}
	if want := []string{"T2: works", "T3: works"}; !reflect.DeepEqual(closing.Acceptance, want) {
		t.Errorf("closing acceptance = %v, want %v", closing.Acceptance, want)
	}
	if !strings.Contains(closing.Prompt, "Build T2.") || !strings.Contains(closing.Prompt, "members.go") {
		t.Errorf("the closing task does not say what the files had to do:\n%s", closing.Prompt)
	}
	if err := ValidateTasks(defs); err != nil {
		t.Error(err)
	}
	if keys := []string{defs[0].Key, defs[1].Key, defs[2].Key, defs[3].Key, defs[4].Key}; !reflect.DeepEqual(keys, []string{"T1", "T2", "T3", "loans", "T4"}) {
		t.Errorf("order = %v", keys)
	}
}

// Two files of one group that both change a third keep their order (C7).
func TestFormClustersKeepsTheOrderOfASharedFile(t *testing.T) {
	got := byKeyOf(FormClusters([]TaskDef{
		part("T1", "g", PartSetup, []string{"a.go", "a_test.go"}, nil),
		part("T2", "g", PartFile, []string{"a.go"}, nil),
		part("T3", "g", PartFile, []string{"a.go"}, []string{"T2"}),
	}))
	wantWaits(t, got["T3"], "T1", "T2")
}

// What a file needs from outside its group is there before the group starts.
func TestFormClustersMovesOutsideWaitsToTheSetup(t *testing.T) {
	got := byKeyOf(FormClusters([]TaskDef{
		part("T0", "", "", []string{"store.go"}, nil),
		part("T1", "g", PartSetup, []string{"a.go", "a_test.go"}, nil),
		part("T2", "g", PartFile, []string{"a.go"}, []string{"T0"}),
	}))
	wantWaits(t, got["T1"], "T0")
	wantWaits(t, got["T2"], "T1")
}

// A group that uses another one's names starts as soon as those names are there, and is closed after it (C3).
func TestAGroupWaitsForNamesOfAnotherNotForItsCode(t *testing.T) {
	got := byKeyOf(FormClusters([]TaskDef{
		part("T1", "store", PartSetup, []string{"store.go", "store_test.go"}, nil),
		part("T2", "store", PartFile, []string{"store.go"}, nil),
		part("T3", "web", PartSetup, []string{"web.go", "web_test.go"}, nil),
		part("T4", "web", PartFile, []string{"web.go"}, []string{"T2"}),
	}))
	wantWaits(t, got["T3"], "T1")
	wantWaits(t, got["T4"], "T3")
	wantWaits(t, got["web"], "store", "T3", "T4")
}

// Two groups that write the same file are done one after the other (T4).
func TestGroupsThatShareAFileFollowEachOther(t *testing.T) {
	got := byKeyOf(FormClusters([]TaskDef{
		part("T1", "one", PartSetup, []string{"app.go", "app_test.go"}, nil),
		part("T2", "one", PartFile, []string{"app.go"}, nil),
		part("T3", "two", PartSetup, []string{"app.go", "web.go", "web_test.go"}, nil),
		part("T4", "two", PartFile, []string{"app.go"}, []string{"T2"}),
		part("T5", "two", PartFile, []string{"web.go"}, nil),
	}))
	wantWaits(t, got["T3"], "one")
}

func TestFormClustersLeavesAPlanWithoutGroupsAlone(t *testing.T) {
	in := []TaskDef{part("T1", "", "", []string{"a.go"}, nil), part("T2", "", "", []string{"b.go"}, []string{"T1"})}
	if got := FormClusters(in); !reflect.DeepEqual(got, in) {
		t.Errorf("changed: %+v", got)
	}
}
