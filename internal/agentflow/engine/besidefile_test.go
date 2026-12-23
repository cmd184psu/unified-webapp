package engine

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// A worker fixing static/app.js needed its test and stylesheet, and AF could grant neither without the owner.
func TestFilesBesideTheTasksOwnAreApprovedWithoutTheOwner(t *testing.T) {
	task := model.Task{TaskDef: model.TaskDef{FilesTouched: []string{"static/app.js"}}}
	for _, p := range []string{"static/app.test.js", "static/style.css", "static/helper.js"} {
		if !safeNeededPath(model.FRD{}, task, p, false) {
			t.Errorf("%s was left to the owner", p)
		}
	}
	for _, p := range []string{"main.go", "internal/server/server.go", "static/package.json", "static/.env", "static/../main.go", "/etc/hosts", "static/x.lock"} {
		if safeNeededPath(model.FRD{}, task, p, false) {
			t.Errorf("%s was approved without the owner", p)
		}
	}
	forbidden := model.FRD{Constraints: []string{"Tasks must not change static/style.css."}}
	if safeNeededPath(forbidden, task, "static/style.css", false) {
		t.Error("a file the requirements forbid was approved")
	}
}
