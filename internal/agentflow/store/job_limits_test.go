package store

import "testing"

func TestJobLimitSettingsDefaultsAndValidation(t *testing.T) {
	s, _ := openTemp(t)
	got, err := s.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.JobPerAccountLimit != 4 || got.JobNodeLimit != 4 {
		t.Fatalf("job limit defaults = %d/%d, want 4/4", got.JobPerAccountLimit, got.JobNodeLimit)
	}
	for _, tc := range []struct {
		name  string
		patch map[string]string
		field string
	}{
		{"account zero", map[string]string{"job_per_account_limit": "0"}, "job_per_account_limit"},
		{"account negative", map[string]string{"job_per_account_limit": "-1"}, "job_per_account_limit"},
		{"account text", map[string]string{"job_per_account_limit": "many"}, "job_per_account_limit"},
		{"node zero", map[string]string{"job_node_limit": "0"}, "job_node_limit"},
		{"node negative", map[string]string{"job_node_limit": "-2"}, "job_node_limit"},
		{"node text", map[string]string{"job_node_limit": "lots"}, "job_node_limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantField(t, s.UpdateSettings(ctx, "t", tc.patch), tc.field)
		})
	}
	if err := s.UpdateSettings(ctx, "t", map[string]string{"job_per_account_limit": "2", "job_node_limit": "3"}); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetSettings(ctx)
	if err != nil || got.JobPerAccountLimit != 2 || got.JobNodeLimit != 3 {
		t.Fatalf("job limits = %d/%d, %v; want 2/3", got.JobPerAccountLimit, got.JobNodeLimit, err)
	}
}

func TestJobBuildLimitDefaultAndValidation(t *testing.T) {
	s, _ := openTemp(t)
	got, err := s.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.JobBuildLimit != 2 {
		t.Fatalf("job_build_limit default = %d, want 2", got.JobBuildLimit)
	}
	for _, tc := range []struct {
		name  string
		patch map[string]string
		field string
	}{
		{"zero", map[string]string{"job_build_limit": "0"}, "job_build_limit"},
		{"negative", map[string]string{"job_build_limit": "-1"}, "job_build_limit"},
		{"text", map[string]string{"job_build_limit": "many"}, "job_build_limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantField(t, s.UpdateSettings(ctx, "t", tc.patch), tc.field)
		})
	}
	if err := s.UpdateSettings(ctx, "t", map[string]string{"job_build_limit": "3"}); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetSettings(ctx)
	if err != nil || got.JobBuildLimit != 3 {
		t.Fatalf("job_build_limit = %d, %v; want 3", got.JobBuildLimit, err)
	}
}

func TestBackendAccountLabelStoredAndValidated(t *testing.T) {
	s, _ := openTemp(t)
	b := goodBackend("a")
	b.Account = "login-1"
	if err := s.CreateBackend(ctx, "t", b); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetBackend(ctx, "a")
	if err != nil || got.Account != "login-1" {
		t.Fatalf("created account = %q, %v; want login-1", got.Account, err)
	}
	got.Account = "org-x"
	if err := s.UpdateBackend(ctx, "t", got); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetBackend(ctx, "a")
	if err != nil || got.Account != "org-x" {
		t.Fatalf("updated account = %q, %v; want org-x", got.Account, err)
	}
	// Empty clears the label and is allowed.
	got.Account = ""
	if err := s.UpdateBackend(ctx, "t", got); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.GetBackend(ctx, "a"); got.Account != "" {
		t.Fatalf("cleared account = %q, want empty", got.Account)
	}
	bad := goodBackend("b")
	bad.Account = " padded"
	wantField(t, s.CreateBackend(ctx, "t", bad), "account")
	bad = goodBackend("c")
	bad.Account = "bad\nline"
	wantField(t, s.CreateBackend(ctx, "t", bad), "account")
}
