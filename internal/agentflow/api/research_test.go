package api

import (
	"reflect"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// What research may use is set for a project like everything else, and stays when something else is changed.
func TestProjectResearchSetup(t *testing.T) {
	e := newEnv(t, envOpt{})
	folder := t.TempDir()
	want := model.ResearchSetup{Read: []string{folder}, Tools: []model.ResearchTool{{Name: "ghidra", Use: "Run show.sh.", Show: "show.sh"}}}
	e.addProject("p1")
	v := decode[ProjectView](t, e.ok("PATCH", "/api/projects/p1", map[string]any{"research": want}, 200))
	if !reflect.DeepEqual(v.Research, want) {
		t.Fatalf("research = %+v", v.Research)
	}
	v = decode[ProjectView](t, e.ok("PATCH", "/api/projects/p1", map[string]any{"feedback_cmds": []string{"make"}}, 200))
	if !reflect.DeepEqual(v.Research, want) {
		t.Errorf("another change took the research setup along: %+v", v.Research)
	}
	e.field("PATCH", "/api/projects/p1", map[string]any{"research": map[string]any{"read": []string{"/no/such/folder"}}}, "research.read[0]")
}
