package client

import (
	"context"
	"reflect"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

func TestSessionInfoListInfoReportsLiveSession(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialClient(t, sock)
	name := "infosess"
	argv := []string{"/bin/sh", "-c", "sleep 30"}
	spec := proto.Spec{Name: name, Argv: argv, Cols: 90, Rows: 30}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}

	byName, err := c.ListInfo(context.Background(), "")
	if err != nil {
		t.Fatalf("list info: %v", err)
	}
	info, ok := byName[name]
	if !ok {
		t.Fatalf("session_info missing %q: %v", name, byName)
	}
	if !reflect.DeepEqual(info.Command, argv) {
		t.Fatalf("command = %v, want %v", info.Command, argv)
	}
	if info.Dead {
		t.Fatal("live session reported dead")
	}
	if info.Cols != 90 || info.Rows != 30 {
		t.Fatalf("size = %dx%d, want 90x30", info.Cols, info.Rows)
	}
	age := time.Since(time.UnixMilli(info.Started))
	if age < 0 || age > time.Minute {
		t.Fatalf("started = %v, age = %v, want within the last minute", time.UnixMilli(info.Started), age)
	}
}
