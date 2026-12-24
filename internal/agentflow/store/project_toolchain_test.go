package store

import (
	"path/filepath"
	"testing"
)

// TestProjectToolchainSettingsRoundTrip: toolchains, feedback_env and
// verify_in_copy are stored, read back and updated (AF-6).
func TestProjectToolchainSettingsRoundTrip(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	repo := mkRepo(t)
	p := Project{Slug: "cs", RepoPath: repo, ModelScope: "local",
		Toolchains: []string{"dotnet"}, FeedbackEnv: map[string]string{"CIV3_PATH": "/civ3"}, VerifyInCopy: true}
	if err := s.CreateProject(ctx, "t", p); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetProject(ctx, "cs")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Toolchains) != 1 || got.Toolchains[0] != "dotnet" || got.FeedbackEnv["CIV3_PATH"] != "/civ3" || !got.VerifyInCopy {
		t.Fatalf("after create: %+v", got)
	}
	got.Toolchains, got.FeedbackEnv, got.VerifyInCopy = nil, nil, false
	if err := s.UpdateProject(ctx, "t", got); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetProject(ctx, "cs")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Toolchains) != 0 || len(got.FeedbackEnv) != 0 || got.VerifyInCopy {
		t.Fatalf("after clearing: %+v", got)
	}
}

// TestProjectToolchainSettingsValidation: an unknown or repeated toolchain, a
// malformed or blank variable, and HOME or PATH are refused naming the field.
func TestProjectToolchainSettingsValidation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	repo := mkRepo(t)
	for _, c := range []struct {
		name  string
		p     Project
		field string
	}{
		{"unknown", Project{Toolchains: []string{"ruby"}}, "toolchains[0]"},
		{"twice", Project{Toolchains: []string{"dotnet", "dotnet"}}, "toolchains[1]"},
		{"bad name", Project{FeedbackEnv: map[string]string{"CIV3 PATH": "/c"}}, "feedback_env.CIV3 PATH"},
		{"blank", Project{FeedbackEnv: map[string]string{"CIV3_PATH": "  "}}, "feedback_env.CIV3_PATH"},
		{"home", Project{FeedbackEnv: map[string]string{"HOME": "/h"}}, "feedback_env.HOME"},
		{"path", Project{FeedbackEnv: map[string]string{"PATH": "/bin"}}, "feedback_env.PATH"},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.p.Slug, c.p.RepoPath, c.p.ModelScope = "p-"+c.name, repo, "local"
			c.p.Slug = "p" + c.name[:1]
			wantField(t, s.CreateProject(ctx, "t", c.p), c.field)
		})
	}
}

func TestRequiredFeedbackEnvProjectSettings(t *testing.T) {
	db := filepath.Join(t.TempDir(), "agentflow.db")
	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	p := Project{
		Slug: "inputs", RepoPath: mkRepo(t), ModelScope: "local",
		FeedbackEnv:         map[string]string{"FIXTURE": "one", "SECOND": "two"},
		RequiredFeedbackEnv: []string{"FIXTURE"},
		Limits:              map[string]string{"max_attempts": "6"},
	}
	if err := s.CreateProject(t.Context(), "test", p); err != nil {
		t.Fatal(err)
	}
	legacy := Project{Slug: "legacy", RepoPath: p.RepoPath, ModelScope: "local"}
	if err := s.CreateProject(t.Context(), "test", legacy); err != nil {
		t.Fatal(err)
	}
	p.RequiredFeedbackEnv = []string{"SECOND"}
	if err := s.UpdateProject(t.Context(), "test", p); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	s = reopened
	projects, err := s.ListProjects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 2 || projects[0].Slug != p.Slug || len(projects[0].RequiredFeedbackEnv) != 1 ||
		projects[0].RequiredFeedbackEnv[0] != "SECOND" || len(projects[1].RequiredFeedbackEnv) != 0 {
		t.Fatalf("unexpected declarations after reopen: %+v", projects)
	}
	settings, err := s.EffectiveSettings(t.Context(), p.Slug)
	if err != nil || settings.MaxAttempts != 6 {
		t.Fatalf("project limits did not round trip: max_attempts = %d, err = %v", settings.MaxAttempts, err)
	}
	key := requiredFeedbackEnvPrefix + p.Slug
	wantField(t, s.UpdateSettings(t.Context(), "test", map[string]string{key: "[]"}), key)
	value, err := s.Setting(t.Context(), key)
	if err != nil || value != `["SECOND"]` {
		t.Fatalf("global settings patch changed the project setting: %q, %v", value, err)
	}
	if err := s.DeleteProject(t.Context(), "test", p.Slug); err != nil {
		t.Fatal(err)
	}
	value, err = s.Setting(t.Context(), key)
	if err != nil || value != "" {
		t.Fatalf("project settings remained after deletion: %q, %v", value, err)
	}
	p.RequiredFeedbackEnv = nil
	if err := s.CreateProject(t.Context(), "test", p); err != nil {
		t.Fatal(err)
	}
	recreated, err := s.GetProject(t.Context(), p.Slug)
	if err != nil || len(recreated.RequiredFeedbackEnv) != 0 {
		t.Fatalf("recreated project inherited a declaration: %v, %v", recreated.RequiredFeedbackEnv, err)
	}
}
