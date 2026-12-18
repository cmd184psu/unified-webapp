package model

import (
	"strings"
	"testing"
)

func coverageFRD() FRD {
	return FRD{
		Requirements: []FRDRequirement{{ID: "R1", Description: "api"}, {ID: "R2", Description: "page"}},
		AcceptanceCriteria: []FRDAC{
			{ID: "AC1", Requirements: []string{"R1"}, Criterion: "add works"},
			{ID: "AC2", Requirements: []string{"R2"}, Criterion: "page served"},
		},
	}
}

func TestQueueCoverageProblems(t *testing.T) {
	ok := []TaskDef{
		{Key: "T001", Acceptance: []string{"R1: add works", "AC1: add"}, FilesTouched: []string{"main.go", "main_test.go"}},
		{Key: "T002", Acceptance: []string{"R2: page", "AC2: served"}, FilesTouched: []string{"page.go"}},
	}
	if p := QueueCoverageProblems(coverageFRD(), ok); len(p) != 0 {
		t.Fatalf("a complete queue has problems: %v", p)
	}

	cases := []struct {
		name string
		defs []TaskDef
		want string
	}{
		{"label not in the FRD", []TaskDef{
			{Key: "T001", Acceptance: []string{"R1: a", "AC1: a", "R18: invented"}},
			{Key: "T002", Acceptance: []string{"R2: p", "AC2: p"}},
		}, "R18"},
		{"requirement never cited", []TaskDef{
			{Key: "T001", Acceptance: []string{"R1: a", "AC1: a"}},
		}, "R2"},
		{"acceptance criterion never cited", []TaskDef{
			{Key: "T001", Acceptance: []string{"R1: a", "AC1: a"}},
			{Key: "T002", Acceptance: []string{"R2: p"}},
		}, "AC2"},
		{"go test in a tests directory", []TaskDef{
			{Key: "T001", Acceptance: []string{"R1: a", "AC1: a"}, FilesTouched: []string{"tests/math_test.go"}},
			{Key: "T002", Acceptance: []string{"R2: p", "AC2: p"}},
		}, "tests/math_test.go"},
		{"main.go comes after the first root Go task", []TaskDef{
			{Key: "T001", Acceptance: []string{"R1: a", "AC1: a"}, FilesTouched: []string{"go.mod", "calc.go", "calc_test.go"}},
			{Key: "T002", Acceptance: []string{"R2: p", "AC2: p"}, FilesTouched: []string{"main.go"}},
		}, "main.go comes later"},
		{"store task adds column without model file", []TaskDef{
			{Key: "T001", Acceptance: []string{"R1: a", "AC1: a", "R2: p", "AC2: p"}, FilesTouched: []string{"store.go"}},
		}, "store.go"},
	}
	for _, c := range cases {
		p := QueueCoverageProblems(coverageFRD(), c.defs)
		if len(p) == 0 || !strings.Contains(strings.Join(p, "\n"), c.want) {
			t.Errorf("%s: want a problem naming %q, got %v", c.name, c.want, p)
		}
	}
}

func TestQueueCoverageViaAcceptanceCriterion(t *testing.T) {
	// a requirement counts as covered when a cited criterion belongs to it
	defs := []TaskDef{
		{Key: "T001", Acceptance: []string{"AC1: add", "AC2: page"}},
	}
	if p := QueueCoverageProblems(coverageFRD(), defs); len(p) != 0 {
		t.Fatalf("criteria that link the requirements cover them: %v", p)
	}
}

func TestQueueCoverageSkipsFRDWithoutIDs(t *testing.T) {
	if p := QueueCoverageProblems(FRD{}, []TaskDef{{Key: "T001", Acceptance: []string{"x"}}}); len(p) != 0 {
		t.Fatalf("an FRD with no requirements has nothing to cover: %v", p)
	}
}

func TestQueueCoveragePersistedFieldNeedsModel(t *testing.T) {
	defs := []TaskDef{
		{Key: "T001", Acceptance: []string{"R1: a", "AC1: a", "R2: p", "AC2: p"}, FilesTouched: []string{"store.go", "model.go"}},
	}
	if p := QueueCoverageProblems(coverageFRD(), defs); len(p) != 0 {
		t.Fatalf("store task with declaring model file should pass: %v", p)
	}
}

func TestQueueCoverageRestoreNotPersisted(t *testing.T) {
	defs := []TaskDef{
		{Key: "T001", Acceptance: []string{"R1: a", "AC1: a", "R2: p", "AC2: p"}, FilesTouched: []string{"restore.go"}},
	}
	if p := QueueCoverageProblems(coverageFRD(), defs); len(p) != 0 {
		t.Fatalf("restore.go should not be treated as a store file: %v", p)
	}
}

func TestQueueCoverageDocDatabaseNotPersisted(t *testing.T) {
	defs := []TaskDef{
		{Key: "T001", Acceptance: []string{"R1: a", "AC1: a", "R2: p", "AC2: p"}, FilesTouched: []string{"docs/database.md"}},
	}
	if p := QueueCoverageProblems(coverageFRD(), defs); len(p) != 0 {
		t.Fatalf("docs/database.md should not be treated as a persisted data file: %v", p)
	}
}

func TestQueueCoverageDocMigrationReadmeNotPersisted(t *testing.T) {
	defs := []TaskDef{
		{Key: "T001", Acceptance: []string{"R1: a", "AC1: a", "R2: p", "AC2: p"}, FilesTouched: []string{"docs/migrations/README.md"}},
	}
	if p := QueueCoverageProblems(coverageFRD(), defs); len(p) != 0 {
		t.Fatalf("docs/migrations/README.md should not be treated as a persisted data file: %v", p)
	}
}

func TestQueueCoverageModelTestNotDeclaring(t *testing.T) {
	defs := []TaskDef{
		{Key: "T001", Acceptance: []string{"R1: a", "AC1: a", "R2: p", "AC2: p"}, FilesTouched: []string{"store.go", "internal/model/widget_test.go"}},
	}
	p := QueueCoverageProblems(coverageFRD(), defs)
	if len(p) == 0 || !strings.Contains(strings.Join(p, "\n"), "store.go") {
		t.Fatalf("a model test file must not count as the declaring model file: %v", p)
	}
}

func TestIsPersistedDataFileStoreComponent(t *testing.T) {
	if isPersistedDataFile("restore.go") {
		t.Fatal("restore.go must not be classified as a persisted data file")
	}
	if !isPersistedDataFile("store.go") {
		t.Fatal("store.go must be classified as a persisted data file")
	}
	if !isPersistedDataFile("internal/persistence/SQLStore.go") {
		t.Fatal("SQLStore.go must be classified as a persisted data file")
	}
}

func TestIsPersistedDataFileSQLCaseInsensitive(t *testing.T) {
	if !isPersistedDataFile("ddl/001_add_status.SQL") {
		t.Fatal("001_add_status.SQL must be classified as a persisted data file")
	}
}

func TestIsModelFileSQLModelCaseInsensitive(t *testing.T) {
	if !isModelFile("internal/domain/SQLModel.go") {
		t.Fatal("SQLModel.go must count as a declaring model file")
	}
	if isModelFile("internal/domain/SQLModel_test.go") {
		t.Fatal("SQLModel_test.go must not count as a declaring model file")
	}
}

func TestQueueCoverageSQLStoreMissingModel(t *testing.T) {
	defs := []TaskDef{
		{Key: "T001", Acceptance: []string{"R1: a", "AC1: a", "R2: p", "AC2: p"}, FilesTouched: []string{"internal/persistence/SQLStore.go"}},
	}
	p := QueueCoverageProblems(coverageFRD(), defs)
	if len(p) == 0 || !strings.Contains(strings.Join(p, "\n"), "SQLStore.go") {
		t.Fatalf("SQLStore.go without a declaring model file should report a missing-model diagnostic: %v", p)
	}
}

func TestQueueCoverageSQLStoreAndSQLModelClears(t *testing.T) {
	defs := []TaskDef{
		{Key: "T001", Acceptance: []string{"R1: a", "AC1: a", "R2: p", "AC2: p"}, FilesTouched: []string{"internal/persistence/SQLStore.go", "internal/domain/SQLModel.go"}},
	}
	if p := QueueCoverageProblems(coverageFRD(), defs); len(p) != 0 {
		t.Fatalf("SQLStore.go paired with SQLModel.go should pass: %v", p)
	}
}

func TestQueueCoverageSQLMigrationMissingModel(t *testing.T) {
	defs := []TaskDef{
		{Key: "T001", Acceptance: []string{"R1: a", "AC1: a", "R2: p", "AC2: p"}, FilesTouched: []string{"ddl/001_add_status.SQL"}},
	}
	p := QueueCoverageProblems(coverageFRD(), defs)
	if len(p) == 0 || !strings.Contains(strings.Join(p, "\n"), "001_add_status.SQL") {
		t.Fatalf("001_add_status.SQL without a declaring model file should report a missing-model diagnostic: %v", p)
	}
}

func TestIsPersistedDataFileExcludesDocs(t *testing.T) {
	if isPersistedDataFile("docs/database.md") {
		t.Fatal("docs/database.md must not be classified as a persisted data file")
	}
	if isPersistedDataFile("docs/migrations/README.md") {
		t.Fatal("docs/migrations/README.md must not be classified as a persisted data file")
	}
}

func TestIsModelFileExcludesTests(t *testing.T) {
	if isModelFile("internal/model/widget_test.go") {
		t.Fatal("a test file must not count as a declaring model file")
	}
	if !isModelFile("internal/model/widget.go") {
		t.Fatal("widget.go must count as a declaring model file")
	}
	if isModelFile("docs/models/README.md") {
		t.Fatal("a documentation file must not count as a declaring model file")
	}
	if isModelFile("docs/data-model.md") {
		t.Fatal("a documentation file must not count as a declaring model file")
	}
	if isModelFile("internal/tools/remodel.go") {
		t.Fatal("remodel.go must not count as a declaring model file")
	}
}

func TestQueueCoverageRemodelNotDeclaring(t *testing.T) {
	defs := []TaskDef{
		{Key: "T001", Acceptance: []string{"R1: a", "AC1: a", "R2: p", "AC2: p"}, FilesTouched: []string{"store.go", "internal/tools/remodel.go"}},
	}
	p := QueueCoverageProblems(coverageFRD(), defs)
	if len(p) == 0 || !strings.Contains(strings.Join(p, "\n"), "store.go") {
		t.Fatalf("remodel.go must not count as a declaring model file: %v", p)
	}
}

func TestQueueCoverageDocModelNotDeclaring(t *testing.T) {
	for _, doc := range []string{"docs/models/README.md", "docs/data-model.md"} {
		defs := []TaskDef{
			{Key: "T001", Acceptance: []string{"R1: a", "AC1: a", "R2: p", "AC2: p"}, FilesTouched: []string{"store.go", doc}},
		}
		p := QueueCoverageProblems(coverageFRD(), defs)
		if len(p) == 0 || !strings.Contains(strings.Join(p, "\n"), "store.go") {
			t.Fatalf("paired with %s: expected missing-model diagnostic, got %v", doc, p)
		}
	}
}

func TestQueueCoverageHyphenatedFRDIDs(t *testing.T) {
	f := FRD{
		Requirements: []FRDRequirement{{ID: "FR-0", Description: "api"}, {ID: "R.3", Description: "page"}},
		AcceptanceCriteria: []FRDAC{
			{ID: "FR-0", Requirements: []string{"FR-0"}, Criterion: "add works"},
			{ID: "R.3", Requirements: []string{"R.3"}, Criterion: "page served"},
		},
	}
	defs := []TaskDef{
		{Key: "T001", Acceptance: []string{"FR-0: add works", "FR0: add", "R.3: page served"}},
	}
	if p := QueueCoverageProblems(f, defs); len(p) != 0 {
		t.Fatalf("hyphenated FRD ids should match: %v", p)
	}
}

func TestQueueCoverageSTOREMissingModel(t *testing.T) {
	defs := []TaskDef{
		{Key: "T001", Acceptance: []string{"R1: a", "AC1: a", "R2: p", "AC2: p"}, FilesTouched: []string{"internal/persistence/STORE.go"}},
	}
	p := QueueCoverageProblems(coverageFRD(), defs)
	if len(p) == 0 || !strings.Contains(strings.Join(p, "\n"), "STORE.go") {
		t.Fatalf("STORE.go without a declaring model file should report a missing-model diagnostic: %v", p)
	}
}

func TestQueueCoverageSTOREAndMODELClears(t *testing.T) {
	defs := []TaskDef{
		{Key: "T001", Acceptance: []string{"R1: a", "AC1: a", "R2: p", "AC2: p"}, FilesTouched: []string{"internal/persistence/STORE.go", "internal/domain/MODEL.go"}},
	}
	if p := QueueCoverageProblems(coverageFRD(), defs); len(p) != 0 {
		t.Fatalf("STORE.go paired with MODEL.go should pass: %v", p)
	}
}

func TestIsPersistedDataFileSTOREComponent(t *testing.T) {
	if !isPersistedDataFile("internal/persistence/STORE.go") {
		t.Fatal("STORE.go must be classified as a persisted data file")
	}
}

func TestIsModelFileMODELComponent(t *testing.T) {
	if !isModelFile("internal/domain/MODEL.go") {
		t.Fatal("MODEL.go must count as a declaring model file")
	}
	if isModelFile("internal/domain/MODEL_test.go") {
		t.Fatal("MODEL_test.go must not count as a declaring model file")
	}
}

// internal/agentflow/schema holds the JSON schemas of model replies (roles.go, parse.go, jsonschema.go), not
// a database schema: a task that edits it needs no declaring model file. Other schema paths still count.
func TestOutputSchemaPackageIsNotPersistedData(t *testing.T) {
	for _, p := range []string{"internal/agentflow/schema/jsonschema.go", "internal/agentflow/schema/roles.go", "internal/agentflow/schema/parse.go"} {
		if isPersistedDataFile(p) {
			t.Errorf("%s is the output-schema package, not persisted data", p)
		}
	}
	for _, p := range []string{"db/schema/users.go", "internal/agentflow/store/schema.go", "schema.sql", "internal/agentflow/store/migrate_86.go"} {
		if !isPersistedDataFile(p) {
			t.Errorf("%s is persisted data and must still count", p)
		}
	}
}
