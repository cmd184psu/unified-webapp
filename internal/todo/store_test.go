package todo

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func newTempStore(t *testing.T) *Store {
	t.Helper()
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return s
}

// ── Subjects ─────────────────────────────────────────────────────────────────

func TestSubjects_EmptyDir(t *testing.T) {
	s := newTempStore(t)
	subs, err := s.Subjects()
	if err != nil {
		t.Fatalf("Subjects: %v", err)
	}
	if len(subs) != 0 {
		t.Errorf("want 0 subjects, got %d", len(subs))
	}
}

func TestSubjects_ListsDirectories(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "home"), 0755)
	os.MkdirAll(filepath.Join(dir, "work"), 0755)
	os.WriteFile(filepath.Join(dir, "home", "shopping.json"), []byte(`[]`), 0644)

	s, _ := NewStore(dir)
	subs, err := s.Subjects()
	if err != nil {
		t.Fatalf("Subjects: %v", err)
	}
	if len(subs) != 2 {
		t.Fatalf("want 2 subjects, got %d", len(subs))
	}
	found := map[string]bool{}
	for _, sub := range subs {
		found[sub.Subject] = true
	}
	if !found["home"] || !found["work"] {
		t.Errorf("missing subjects: %v", found)
	}
}

func TestSubjects_NoSyntheticIndexEntry(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "home"), 0755)
	os.WriteFile(filepath.Join(dir, "home", "shopping.json"), []byte(`[]`), 0644)

	s, _ := NewStore(dir)
	subs, _ := s.Subjects()
	if len(subs) != 1 {
		t.Fatalf("want 1 subject, got %d", len(subs))
	}
	for _, e := range subs[0].Entries {
		if e == "home/index.json" {
			t.Errorf("entries should not contain synthetic index.json, got %v", subs[0].Entries)
		}
	}
	if len(subs[0].Entries) != 1 {
		t.Errorf("want 1 entry, got %d: %v", len(subs[0].Entries), subs[0].Entries)
	}
}

func TestSubjects_RealIndexJsonIncludedAsNormalEntry(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "home"), 0755)
	os.WriteFile(filepath.Join(dir, "home", "index.json"), []byte(`{"title":"x","list":[]}`), 0644)
	os.WriteFile(filepath.Join(dir, "home", "shopping.json"), []byte(`[]`), 0644)

	s, _ := NewStore(dir)
	subs, _ := s.Subjects()
	if len(subs) != 1 {
		t.Fatalf("want 1 subject, got %d", len(subs))
	}
	found := map[string]bool{}
	for _, e := range subs[0].Entries {
		found[e] = true
	}
	if !found["home/index.json"] || !found["home/shopping.json"] {
		t.Errorf("missing entries: %v", subs[0].Entries)
	}
	if len(subs[0].Entries) != 2 {
		t.Errorf("want 2 entries, got %d: %v", len(subs[0].Entries), subs[0].Entries)
	}
}

// ── GenerateIndex ─────────────────────────────────────────────────────────────

func TestGenerateIndex_ExcludesIndexJson(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "home"), 0755)
	os.WriteFile(filepath.Join(dir, "home", "index.json"), []byte(`{}`), 0644)
	os.WriteFile(filepath.Join(dir, "home", "shopping.json"), []byte(`[]`), 0644)

	s, _ := NewStore(dir)
	data, err := s.GenerateIndex("home")
	if err != nil {
		t.Fatalf("GenerateIndex: %v", err)
	}
	var idx IndexFile
	if err := json.Unmarshal(data, &idx); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if idx.Title != "Index of home" {
		t.Errorf("title: got %q", idx.Title)
	}
	if len(idx.List) != 1 {
		t.Fatalf("want 1 item, got %d: %v", len(idx.List), idx.List)
	}
	if idx.List[0].JSON != "home/shopping.json" {
		t.Errorf("json field: got %q", idx.List[0].JSON)
	}
}

func TestGenerateIndex_MissingDirectory(t *testing.T) {
	s := newTempStore(t)
	data, err := s.GenerateIndex("nosuchsubject")
	if err != nil {
		t.Fatalf("GenerateIndex on missing dir: %v", err)
	}
	var idx IndexFile
	json.Unmarshal(data, &idx)
	if len(idx.List) != 0 {
		t.Errorf("want empty list, got %d items", len(idx.List))
	}
}

// ── IndexJSONExists ──────────────────────────────────────────────────────────

func TestIndexJSONExists_False_WhenAbsent(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "home"), 0755)

	s, _ := NewStore(dir)
	if s.IndexJSONExists("home") {
		t.Error("want false when no index.json present")
	}
}

func TestIndexJSONExists_True_WhenPresent(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "home"), 0755)
	os.WriteFile(filepath.Join(dir, "home", "index.json"), []byte(`{}`), 0644)

	s, _ := NewStore(dir)
	if !s.IndexJSONExists("home") {
		t.Error("want true when index.json present")
	}
}

func TestIndexJSONExists_False_MissingSubjectDir(t *testing.T) {
	s := newTempStore(t)
	if s.IndexJSONExists("nosuchsubject") {
		t.Error("want false for missing subject directory")
	}
}

// ── ReadFile ──────────────────────────────────────────────────────────────────

func TestReadFile_ExistingFile(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "home"), 0755)
	want := []byte(`{"title":"test","list":[]}`)
	os.WriteFile(filepath.Join(dir, "home", "tasks.json"), want, 0644)

	s, _ := NewStore(dir)
	got, err := s.ReadFile("home", "tasks.json")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestReadFile_CreatesWhenMissing(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "home"), 0755)

	s, _ := NewStore(dir)
	data, err := s.ReadFile("home", "new.json")
	if err != nil {
		t.Fatalf("ReadFile missing: %v", err)
	}
	if len(data) == 0 {
		t.Error("expected non-empty content for new file")
	}
	// File should now exist on disk.
	if _, err := os.Stat(filepath.Join(dir, "home", "new.json")); err != nil {
		t.Errorf("file not created on disk: %v", err)
	}
}

// ── WriteFile ─────────────────────────────────────────────────────────────────

func TestWriteFile_Persists(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "home"), 0755)
	s, _ := NewStore(dir)

	payload := []byte(`{"title":"saved","list":[]}`)
	if err := s.WriteFile("home", "saved.json", payload); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "home", "saved.json"))
	if string(got) != string(payload) {
		t.Errorf("got %q, want %q", got, payload)
	}
}

func TestWriteFile_CreatesSubjectDir(t *testing.T) {
	s := newTempStore(t)
	if err := s.WriteFile("newsubject", "list.json", []byte(`[]`)); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

// ── MoveFile ──────────────────────────────────────────────────────────────────

func TestMoveFile_MovesFile(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "src"), 0755)
	os.WriteFile(filepath.Join(dir, "src", "list.json"), []byte(`[]`), 0644)

	s, _ := NewStore(dir)
	if err := s.MoveFile("src", "list.json", "dst"); err != nil {
		t.Fatalf("MoveFile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "dst", "list.json")); err != nil {
		t.Errorf("file not at destination: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "src", "list.json")); !os.IsNotExist(err) {
		t.Error("file still exists at source")
	}
}

func TestMoveFile_SameSubject_NoOp(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "home"), 0755)
	os.WriteFile(filepath.Join(dir, "home", "list.json"), []byte(`[]`), 0644)

	s, _ := NewStore(dir)
	if err := s.MoveFile("home", "list.json", "home"); err != nil {
		t.Fatalf("MoveFile same subject: %v", err)
	}
}

// ── Concurrency ───────────────────────────────────────────────────────────────

func TestConcurrentWrites_NoRace(t *testing.T) {
	s := newTempStore(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			s.WriteFile("home", "list.json", []byte(`{"title":"t","list":[]}`))
		}(i)
	}
	wg.Wait()
}

func TestConcurrentDifferentSubjects_NoRace(t *testing.T) {
	s := newTempStore(t)
	var wg sync.WaitGroup
	subjects := []string{"alpha", "beta", "gamma"}
	for _, sub := range subjects {
		wg.Add(1)
		go func(subject string) {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				s.WriteFile(subject, "list.json", []byte(`[]`))
				s.ReadFile(subject, "list.json")
			}
		}(sub)
	}
	wg.Wait()
}

func TestSettingsVisibleDuringReplacement(t *testing.T) {
	s := newTempStore(t)
	settings := Settings{CooldownMinutes: 42}
	if err := s.WriteSettings(settings); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 100; i++ {
			if err := s.WriteSettings(settings); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for {
		got, err := s.ReadSettings()
		if err != nil || got != settings {
			<-done
			t.Fatalf("read during save returned %+v, %v", got, err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return
		default:
		}
	}
}

func TestSyntheticPublication(t *testing.T) {
	for _, kind := range []string{"settings", "columns", "list"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			s, err := NewStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, kind+".json")
			if kind == "list" {
				path = filepath.Join(dir, "subject", "list.json")
				if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
					t.Fatal(err)
				}
			}
			// A pre-existing matching name must never be reused or removed.
			sentinel := filepath.Join(filepath.Dir(path), ".todo-existing.tmp")
			if err := os.WriteFile(sentinel, []byte("sentinel"), 0600); err != nil {
				t.Fatal(err)
			}
			write := func(n int) error {
				switch kind {
				case "settings":
					return s.WriteSettings(Settings{CooldownMinutes: n})
				case "columns":
					return s.WriteColumns(ColumnVisibility{Votes: n%2 == 0, Period: n%2 != 0})
				default:
					data, err := json.Marshal(struct {
						Sequence int `json:"sequence"`
					}{n})
					if err != nil {
						return err
					}
					return s.WriteFile("subject", "list.json", data)
				}
			}
			if err := write(0); err != nil {
				t.Fatal(err)
			}
			var writers sync.WaitGroup
			errs := make(chan error, 4)
			for w := 0; w < 4; w++ {
				writers.Add(1)
				go func(w int) {
					defer writers.Done()
					for i := 0; i < 50; i++ {
						if err := write(w*50 + i); err != nil {
							errs <- err
							return
						}
					}
				}(w)
			}
			done := make(chan struct{})
			go func() { writers.Wait(); close(done) }()
			for {
				data, err := os.ReadFile(path)
				if err != nil || !json.Valid(data) {
					<-done
					t.Fatalf("observed invalid document %q: %v", data, err)
				}
				select {
				case <-done:
					goto finished
				default:
				}
			}
		finished:
			close(errs)
			for err := range errs {
				t.Errorf("publication: %v", err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0600 {
				t.Errorf("mode = %04o, want 0600", info.Mode().Perm())
			}
			data, err := os.ReadFile(sentinel)
			if err != nil || string(data) != "sentinel" {
				t.Errorf("existing temporary file changed: %q, %v", data, err)
			}
			matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".todo-*.tmp"))
			if err != nil || len(matches) != 1 || matches[0] != sentinel {
				t.Errorf("temporary files after publication: %v, %v", matches, err)
			}
		})
	}
}

func TestPublicationRenameFailureCleansTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Replacing a non-empty directory fails at rename on supported filesystems.
	target := filepath.Join(dir, "settings.json")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(target, "old.json")
	if err := os.WriteFile(old, []byte(`{"old":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteSettings(Settings{CooldownMinutes: 42}); err == nil {
		t.Fatal("expected replacement to fail")
	}
	data, err := os.ReadFile(old)
	if err != nil || string(data) != `{"old":true}` {
		t.Errorf("old data = %q, %v", data, err)
	}
	info, err := os.Stat(old)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("old mode = %04o", info.Mode().Perm())
	}
	matches, err := filepath.Glob(filepath.Join(dir, ".todo-*.tmp"))
	if err != nil || len(matches) != 0 {
		t.Errorf("temporary files after failure: %v, %v", matches, err)
	}
}

func TestPublicationTemporaryFilesAreUniqueAndLocal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "list.json")
	const count = 8
	type temporaryResult struct {
		name string
		err  error
	}
	ready := make(chan temporaryResult, count)
	release := make(chan struct{})
	errs := make(chan error, count)
	for i := 0; i < count; i++ {
		go func() {
			reachedRename := false
			err := replaceFileWith(path, []byte(`{"list":[]}`), (*os.File).Close, func(old, new string) error {
				reachedRename = true
				ready <- temporaryResult{name: old}
				<-release
				return os.Rename(old, new)
			})
			if !reachedRename {
				ready <- temporaryResult{err: err}
			}
			errs <- err
		}()
	}
	seen := make(map[string]bool)
	for i := 0; i < count; i++ {
		result := <-ready
		if result.err != nil {
			t.Error(result.err)
			continue
		}
		name := result.name
		if filepath.Dir(name) != dir || seen[name] {
			t.Errorf("temporary path is not unique and local: %q", name)
		}
		seen[name] = true
		info, err := os.Stat(name)
		if err != nil {
			t.Error(err)
		} else if info.Mode().Perm() != 0600 {
			t.Errorf("temporary mode = %04o", info.Mode().Perm())
		}
	}
	close(release)
	for i := 0; i < count; i++ {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	matches, err := filepath.Glob(filepath.Join(dir, ".todo-*.tmp"))
	if err != nil || len(matches) != 0 {
		t.Errorf("temporary files after publication: %v, %v", matches, err)
	}
}

func TestPublicationFailurePreservesExistingFile(t *testing.T) {
	for _, failure := range []string{"close", "rename"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "settings.json")
			old := []byte(`{"old":true}`)
			if err := os.WriteFile(path, old, 0640); err != nil {
				t.Fatal(err)
			}
			injected := errors.New("injected " + failure + " failure")
			renameCalled := false
			closeFile := func(f *os.File) error {
				if err := f.Close(); err != nil {
					return err
				}
				if failure == "close" {
					return injected
				}
				return nil
			}
			rename := func(old, new string) error {
				renameCalled = true
				return injected
			}
			if err := replaceFileWith(path, []byte(`{"new":true}`), closeFile, rename); !errors.Is(err, injected) {
				t.Errorf("error = %v, want injected failure", err)
			}
			if renameCalled != (failure == "rename") {
				t.Errorf("rename called = %v after %s failure", renameCalled, failure)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != string(old) {
				t.Errorf("old data = %q, %v", data, err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0640 {
				t.Errorf("old mode = %04o, want 0640", info.Mode().Perm())
			}
			matches, err := filepath.Glob(filepath.Join(dir, ".todo-*.tmp"))
			if err != nil || len(matches) != 0 {
				t.Errorf("temporary files after failure: %v, %v", matches, err)
			}
		})
	}
}

func TestConcurrentListCreationAndWrite(t *testing.T) {
	for i := 0; i < 50; i++ {
		s := newTempStore(t)
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			if _, err := s.ReadFile("subject", "list.json"); err != nil {
				t.Errorf("read: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			<-start
			if err := s.WriteFile("subject", "list.json", []byte(`{"title":"written"}`)); err != nil {
				t.Errorf("write: %v", err)
			}
		}()
		close(start)
		wg.Wait()
		data, err := s.ReadFile("subject", "list.json")
		if err != nil || string(data) != `{"title":"written"}` {
			t.Fatalf("creation overwrote write: %q, %v", data, err)
		}
	}
}
