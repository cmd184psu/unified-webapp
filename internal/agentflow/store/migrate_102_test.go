package store

import "testing"

func TestLimitMigrate102(t *testing.T) {
	s, _ := openTemp(t)
	if v := schemaVersion(t, s.db); v < 102 {
		t.Fatalf("schema version = %d, want 102 or later", v)
	}
	checkHomeUsedUp(t, s)
	checkSeatLastModel(t, s)
	checkSeatLastModelDefaults(t, s)
}

func checkHomeUsedUp(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO home_used_up (home, model, until, reason, since) VALUES ('home-a', 'deepseek-chat', 1700000000, 'hours', 1600000000)`); err != nil {
		t.Fatalf("insert home_used_up: %v", err)
	}
	var home, model, reason string
	var until, since int64
	if err := s.db.QueryRow(`SELECT home, model, until, reason, since FROM home_used_up WHERE home = 'home-a' AND model = 'deepseek-chat'`).Scan(&home, &model, &until, &reason, &since); err != nil {
		t.Fatalf("read home_used_up: %v", err)
	}
	if home != "home-a" || model != "deepseek-chat" || until != 1700000000 || reason != "hours" || since != 1600000000 {
		t.Fatalf("home_used_up = %q %q %d %q %d, want home-a deepseek-chat 1700000000 hours 1600000000", home, model, until, reason, since)
	}
}

func checkSeatLastModel(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO seat_last_model (backend, model, refused_model, refused_until, reclaim) VALUES ('fb-seat', 'deepseek-chat', 'deepseek-reasoner', 1700000000, 1)`); err != nil {
		t.Fatalf("insert seat_last_model: %v", err)
	}
	var backend, lastModel, refusedModel string
	var refusedUntil int64
	var reclaim int
	if err := s.db.QueryRow(`SELECT backend, model, refused_model, refused_until, reclaim FROM seat_last_model WHERE backend = 'fb-seat'`).Scan(&backend, &lastModel, &refusedModel, &refusedUntil, &reclaim); err != nil {
		t.Fatalf("read seat_last_model: %v", err)
	}
	if backend != "fb-seat" || lastModel != "deepseek-chat" || refusedModel != "deepseek-reasoner" || refusedUntil != 1700000000 || reclaim != 1 {
		t.Fatalf("seat_last_model = %q %q %q %d %d, want fb-seat deepseek-chat deepseek-reasoner 1700000000 1", backend, lastModel, refusedModel, refusedUntil, reclaim)
	}
}

func checkSeatLastModelDefaults(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO seat_last_model (backend) VALUES ('fb-default')`); err != nil {
		t.Fatalf("insert seat_last_model defaults: %v", err)
	}
	var lastModel, refusedModel string
	var refusedUntil int64
	var reclaim int
	if err := s.db.QueryRow(`SELECT model, refused_model, refused_until, reclaim FROM seat_last_model WHERE backend = 'fb-default'`).Scan(&lastModel, &refusedModel, &refusedUntil, &reclaim); err != nil {
		t.Fatalf("read seat_last_model defaults: %v", err)
	}
	if lastModel != "" || refusedModel != "" || refusedUntil != 0 || reclaim != 0 {
		t.Fatalf("seat_last_model defaults = %q %q %d %d, want empty empty 0 0", lastModel, refusedModel, refusedUntil, reclaim)
	}
}
