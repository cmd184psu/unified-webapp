package daemon

import (
	"reflect"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

func TestSessionInfoReportsCommandStateSizeAndAge(t *testing.T) {
	argv := []string{"/bin/sh", "-c", "sleep 30"}
	s, err := Start(proto.Spec{Name: "info", Argv: argv, Cols: 90, Rows: 30}, 0)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = s.Kill() })

	info := s.Info()
	if !reflect.DeepEqual(info.Command, argv) {
		t.Fatalf("command = %v, want %v", info.Command, argv)
	}
	if info.Dead {
		t.Fatal("running session reported dead")
	}
	if info.Cols != 90 || info.Rows != 30 {
		t.Fatalf("size = %dx%d, want 90x30", info.Cols, info.Rows)
	}
	age := time.Since(time.UnixMilli(info.Started))
	if age < 0 || age > time.Minute {
		t.Fatalf("started = %v, age = %v, want within the last minute", time.UnixMilli(info.Started), age)
	}
}

func TestSessionInfoDeadAfterProgramExits(t *testing.T) {
	argv := []string{"/bin/sh", "-c", "exit 0"}
	s, err := Start(proto.Spec{Name: "infoexit", Argv: argv}, 0)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = s.Kill() })
	waitForDead(t, s)

	if info := s.Info(); !info.Dead {
		t.Fatal("exited session reported alive")
	}
}
