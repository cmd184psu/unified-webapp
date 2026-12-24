// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fake struct {
	srv   *httptest.Server
	posts []string // "PATH BODY"
	auth  string
}

func newFake(t *testing.T) *fake {
	f := &fake{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.auth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		if r.Method == "POST" {
			f.posts = append(f.posts, r.URL.Path+" "+string(body))
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/heartbeat":
			io.WriteString(w, `{"instanceId":"inst-1"}`)
		case r.URL.Path == "/resume":
			io.WriteString(w, `{"actionable":true,"recommendedNextAction":{"action":"start","reason":"T1 waits"},"cursor":7,"ackSeq":3,
			"tasks":[{"id":"T1","state":"todo","column":"Ready","version":2,"specRevision":1,"ackedSpecRevision":1,"assignee":"deepseek4","title":"Do it"}],
			"inbox":[{"seq":9,"kind":"note","taskId":"T1","content":"hello   there"}]}`)
		case r.URL.Path == "/tasks":
			io.WriteString(w, `{"tasks":[{"id":"T1","state":"todo","column":"Ready","version":2,"title":"Do it"}]}`)
		case r.URL.Path == "/tasks/T1" && r.Method == "GET":
			io.WriteString(w, `{"id":"T1","title":"Do it","state":"todo","objective":"obj","changedFiles":["a","b"]}`)
		case strings.HasSuffix(r.URL.Path, "/transition"):
			io.WriteString(w, `{"state":"done","column":"Review","version":3}`)
		case r.URL.Path == "/rooms":
			io.WriteString(w, `{"rooms":[{"id":"room_1","name":"fs3-build","messageCount":4},{"id":"room_2","name":"oc3-build","messageCount":9}]}`)
		case r.URL.Path == "/rooms/room_1/messages" && r.Method == "GET":
			io.WriteString(w, `{"messages":[{"seq":1,"timestamp":"2026-12-04T10:15:00Z","from":"a","to":"b","content":"one"},{"seq":2,"timestamp":"2026-12-04T10:16:00Z","callsign":"c","content":"two"}]}`)
		case strings.HasSuffix(r.URL.Path, "/messages") && r.Method == "POST":
			io.WriteString(w, `{"id":"m1","seq":5}`)
		default:
			http.Error(w, "nope", 404)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) cli(t *testing.T, stdin string) (*cli, *bytes.Buffer) {
	home := t.TempDir()
	out := &bytes.Buffer{}
	return &cli{base: f.srv.URL, callsign: "deepseek4", cache: filepath.Join(home, "cache"), home: home, token: " tok \n",
		client: f.srv.Client(), out: out, in: strings.NewReader(stdin)}, out
}

func TestReadCommands(t *testing.T) {
	f := newFake(t)
	c, out := f.cli(t, "")
	for _, args := range [][]string{{"resume"}, {"tasks"}, {"task", "T1"}, {"rooms"}, {"read", "fs3", "5"}} {
		if msg := c.run(args); msg != "" {
			t.Fatalf("%v: %s", args, msg)
		}
	}
	if f.auth != "Bearer tok" {
		t.Fatalf("auth %q", f.auth)
	}
	want := []string{
		"actionable        True",
		"recommended       start - T1 waits",
		"cursor            7   ackSeq 3",
		"\nMY TASKS\nT1         todo         Ready                v2 spec r1/acked 1 deepseek4 Do it",
		"INBOX (1 unread)\n  9 note            T1         hello there",
		"objective          obj\nchangedFiles       a, b",
		"fs3-build                room_1                         4 msgs",
		"1 10:15 a -> b            one",
		"2 10:16 c -> -            two",
	}
	for _, w := range want {
		if !strings.Contains(out.String(), w) {
			t.Errorf("missing %q in\n%s", w, out)
		}
	}
	var inst string
	if !c.cacheRead("instance.json", &inst) || inst != "inst-1" {
		t.Fatalf("instance not cached: %q", inst)
	}
}

func TestPollParksThenReportsNew(t *testing.T) {
	f := newFake(t)
	c, out := f.cli(t, "")
	c.run([]string{"poll", "fs3-build"})
	if !strings.Contains(out.String(), "cursor initialised at seq 2") {
		t.Fatalf("first poll: %s", out)
	}
	out.Reset()
	c.run([]string{"poll", "fs3-build"})
	if !strings.Contains(out.String(), "fs3-build: nothing new") {
		t.Fatalf("second poll: %s", out)
	}
}

func TestSendDoneAndTrans(t *testing.T) {
	f := newFake(t)
	c, out := f.cli(t, "from stdin\n")
	if msg := c.run([]string{"send", "fs3-build", "-", "--to", "bob"}); msg != "" {
		t.Fatal(msg)
	}
	if !strings.Contains(out.String(), "sent m1 to fs3-build (seq 5)") || !strings.Contains(f.posts[0], `"to":"bob"`) || !strings.Contains(f.posts[0], "from stdin") {
		t.Fatalf("%s %v", out, f.posts)
	}
	f.posts = nil
	out.Reset()
	notes := filepath.Join(c.home, "sum.txt")
	os.WriteFile(notes, []byte("long summary\n"), 0o644)
	if msg := c.run([]string{"done", "T1", "--summary", "@" + notes, "--tests", "go test", "--files", "a,,b", "--branch", "br", "--room", "fs3-build"}); msg != "" {
		t.Fatal(msg)
	}
	var post, tr map[string]any
	json.Unmarshal([]byte(strings.SplitN(f.posts[0], " ", 2)[1]), &post)
	json.Unmarshal([]byte(strings.SplitN(f.posts[1], " ", 2)[1]), &tr)
	if post["content"] != "DONE T1 br\n\nlong summary\n\nTESTS: go test" || tr["action"] != "done" || len(tr["changedFiles"].([]any)) != 2 {
		t.Fatalf("%v %v", post, tr)
	}
	if !strings.Contains(out.String(), "T1 -> done / Review v3") {
		t.Fatal(out)
	}
	f.posts = nil
	out.Reset()
	c.run([]string{"trans", "T1", "block", "--note", "stuck", "--dry-run"})
	if len(f.posts) != 0 || !strings.Contains(out.String(), "DRY POST /tasks/T1/transition") || !strings.Contains(out.String(), `"note": "stuck"`) {
		t.Fatalf("dry run: %s %v", out, f.posts)
	}
}

func TestErrors(t *testing.T) {
	f := newFake(t)
	c, _ := f.cli(t, "")
	c.token = ""
	if msg := c.run([]string{"rooms"}); !strings.Contains(msg, "no token") {
		t.Fatalf("no token: %q", msg)
	}
	c.token = "t"
	if msg := c.run([]string{"read", "zzz"}); !strings.Contains(msg, "unknown room 'zzz' (have: fs3-build, oc3-build)") {
		t.Fatalf("room: %q", msg)
	}
	if msg := c.run([]string{"task", "nope"}); !strings.Contains(msg, "404") {
		t.Fatalf("404: %q", msg)
	}
	if msg := c.run([]string{"frob"}); !strings.Contains(msg, "unknown command") {
		t.Fatalf("cmd: %q", msg)
	}
	if msg := c.run([]string{"send", "fs3-build", "  "}); !strings.Contains(msg, "empty message") {
		t.Fatalf("empty: %q", msg)
	}
}
