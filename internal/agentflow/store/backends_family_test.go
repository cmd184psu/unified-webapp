package store

import "testing"

func TestBackendModelFamilyRoundTrip(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.AddFamily(ctx, "t", "qwen"); err != nil {
		t.Fatal(err)
	}
	b := Backend{Name: "bfam", Host: "http://localhost:11434", APIType: "ollama", Slots: 1,
		Models: []BackendModel{{Model: "m", Family: "qwen"}}}
	if err := s.CreateBackend(ctx, "t", b); err != nil {
		t.Fatalf("create = %v", err)
	}
	got, err := s.GetBackend(ctx, "bfam")
	if err != nil {
		t.Fatalf("get = %v", err)
	}
	if len(got.Models) != 1 || got.Models[0].Family != "qwen" {
		t.Fatalf("family = %q, want qwen", got.Models[0].Family)
	}
}

func TestBackendModelFamilyEmptyDefault(t *testing.T) {
	s, _ := openTemp(t)
	b := Backend{Name: "bfam2", Host: "http://localhost:11434", APIType: "ollama", Slots: 1,
		Models: []BackendModel{{Model: "m"}}}
	if err := s.CreateBackend(ctx, "t", b); err != nil {
		t.Fatalf("create = %v", err)
	}
	got, err := s.GetBackend(ctx, "bfam2")
	if err != nil {
		t.Fatalf("get = %v", err)
	}
	if len(got.Models) != 1 || got.Models[0].Family != "" {
		t.Fatalf("family = %q, want empty", got.Models[0].Family)
	}
}

func TestBackendModelFamilyRejected(t *testing.T) {
	s, _ := openTemp(t)
	b := Backend{Name: "bfam3", Host: "http://localhost:11434", APIType: "ollama", Slots: 1,
		Models: []BackendModel{{Model: "m", Family: "not-a-family"}}}
	if err := s.CreateBackend(ctx, "t", b); err == nil {
		t.Fatal("create: want ErrInvalid, got nil")
	} else {
		wantField(t, err, "family")
	}

	// UpdateBackend path: create a valid backend first, then reject a bad family.
	if err := s.AddFamily(ctx, "t", "qwen"); err != nil {
		t.Fatal(err)
	}
	b2 := Backend{Name: "bfam4", Host: "http://localhost:11434", APIType: "ollama", Slots: 1,
		Models: []BackendModel{{Model: "m", Family: "qwen"}}}
	if err := s.CreateBackend(ctx, "t", b2); err != nil {
		t.Fatalf("create = %v", err)
	}
	b2.Models[0].Family = "not-a-family"
	if err := s.UpdateBackend(ctx, "t", b2); err == nil {
		t.Fatal("update: want ErrInvalid, got nil")
	} else {
		wantField(t, err, "family")
	}
}
