package termsvc_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/platform/config"
	"cmd184psu/unified-webapp/internal/termsvc"
	"cmd184psu/unified-webapp/internal/termsvc/client"
	"cmd184psu/unified-webapp/internal/termsvc/daemon"
	"cmd184psu/unified-webapp/internal/termsvc/proto"

	"github.com/gorilla/websocket"
	"go.uber.org/goleak"
)

func staticDirForBuild(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html>INDEX"), 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	return dir
}

func startTermDaemon(t *testing.T) string {
	t.Helper()
	return startTermDaemonWithCap(t, 0)
}

func startTermDaemonWithCap(t *testing.T, cap int) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ds")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "t.sock")
	d := daemon.New(sock, cap, 0)
	if err := d.Listen(sock); err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = d.Serve(context.Background()) }()
	t.Cleanup(func() { d.Close() })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if conn, err := net.Dial("unix", sock); err == nil {
			conn.Close()
			return sock
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("daemon socket not ready")
	return sock
}

func TestBuildStartsNoBackgroundGoroutines(t *testing.T) {
	defer goleak.VerifyNone(t)

	dir := staticDirForBuild(t)
	cfg := config.TermsvcConfig{
		StaticDir:  dir,
		SocketPath: "/tmp/does-not-matter.sock",
	}
	h, err := termsvc.Build(cfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if h == nil {
		t.Fatal("nil handler")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 200 {
		t.Fatalf("GET / = %d, want 200", rec.Code)
	}
}

func TestBuildRejectsUnusableStaticDir(t *testing.T) {
	cfg := config.TermsvcConfig{
		StaticDir: filepath.Join(t.TempDir(), "does-not-exist"),
	}
	if _, err := termsvc.Build(cfg); err == nil {
		t.Fatal("expected error")
	} else if !strings.Contains(err.Error(), "static_dir") {
		t.Fatalf("error should name static_dir, got: %v", err)
	}
}

func dialWS(t *testing.T, srvURL string) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(srvURL, "http") + "/api/termsvc/ws"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func readWSMessages(t *testing.T, conn *websocket.Conn, deadline time.Duration) (binary []byte, texts [][]byte) {
	t.Helper()
	end := time.Now().Add(deadline)
	for time.Now().Before(end) {
		conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		mt, data, err := conn.ReadMessage()
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return binary, texts
		}
		cp := append([]byte(nil), data...)
		if mt == websocket.BinaryMessage {
			if binary == nil {
				binary = cp
			} else {
				binary = append(binary, cp...)
			}
		} else {
			texts = append(texts, cp)
		}
	}
	return binary, texts
}

func TestTermsvcAttachStreamsOutput(t *testing.T) {
	sock := startTermDaemon(t)
	c, err := client.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	name := "wsess"
	spec := proto.Spec{Name: name, Argv: []string{"/bin/sh", "-c", "printf hello; sleep 30"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatal(err)
	}

	staticDir := staticDirForBuild(t)
	cfg := config.TermsvcConfig{StaticDir: staticDir, SocketPath: sock}
	h, err := termsvc.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	conn := dialWS(t, srv.URL)
	defer conn.Close()

	if err := conn.WriteJSON(map[string]any{"type": "attach", "name": name, "cols": 80, "rows": 24}); err != nil {
		t.Fatal(err)
	}

	gotOutput := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		mt, data, err := conn.ReadMessage()
		if err != nil {
			continue
		}
		if mt == websocket.BinaryMessage && strings.Contains(string(data), "hello") {
			gotOutput = true
			break
		}
	}
	if !gotOutput {
		t.Fatal("did not receive streamed output")
	}

	conn.Close()
	time.Sleep(200 * time.Millisecond)

	sessions, err := c.List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range sessions {
		if s == name {
			found = true
		}
	}
	if !found {
		t.Fatalf("session not listed after detach: %v", sessions)
	}
	alive, err := c.Has(context.Background(), name)
	if err != nil || !alive {
		t.Fatalf("session not alive: alive=%v err=%v", alive, err)
	}
	dead, err := c.Dead(context.Background(), name)
	if err != nil || dead {
		t.Fatalf("session dead: dead=%v err=%v", dead, err)
	}

	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body := make([]byte, 1024)
	n, _ := resp.Body.Read(body)
	if resp.StatusCode != 200 || !strings.Contains(string(body[:n]), "INDEX") {
		t.Fatalf("static page not served: status=%d body=%s", resp.StatusCode, string(body[:n]))
	}
}

func TestTermsvcResizeResizesPTY(t *testing.T) {
	sock := startTermDaemon(t)
	c, err := client.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	name := "rsess"
	spec := proto.Spec{Name: name, Argv: []string{"/bin/sh", "-c", "while read line; do stty size; done"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatal(err)
	}

	staticDir := staticDirForBuild(t)
	cfg := config.TermsvcConfig{StaticDir: staticDir, SocketPath: sock}
	h, err := termsvc.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	conn := dialWS(t, srv.URL)
	defer conn.Close()

	if err := conn.WriteJSON(map[string]any{"type": "attach", "name": name, "cols": 80, "rows": 24}); err != nil {
		t.Fatal(err)
	}
	// wait for connected
	deadline := time.Now().Add(5 * time.Second)
	connected := false
	for time.Now().Before(deadline) && !connected {
		conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		_, data, err := conn.ReadMessage()
		if err != nil {
			continue
		}
		if strings.Contains(string(data), "connected") {
			connected = true
		}
	}
	if !connected {
		t.Fatal("not connected")
	}

	if err := conn.WriteJSON(map[string]any{"type": "resize", "cols": 40, "rows": 12}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)

	// send input to trigger stty size
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("\n")); err != nil {
		t.Fatal(err)
	}

	got := false
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !got {
		conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		mt, data, err := conn.ReadMessage()
		if err != nil {
			continue
		}
		if mt == websocket.BinaryMessage && strings.Contains(string(data), "12 40") {
			got = true
		}
	}
	if !got {
		t.Fatal("did not observe resized size 12 40")
	}
}

func TestTermsvcHTTPRoutes(t *testing.T) {
	sock := startTermDaemon(t)
	c, err := client.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	staticDir := staticDirForBuild(t)
	cfg := config.TermsvcConfig{StaticDir: staticDir, SocketPath: sock}
	h, err := termsvc.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	// list empty shape
	resp, err := http.Get(srv.URL + "/api/termsvc/sessions")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("list status = %d", resp.StatusCode)
	}
	var lr map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&lr); err != nil {
		t.Fatal(err)
	}
	sess, ok := lr["sessions"].([]any)
	if !ok {
		t.Fatalf("sessions not array: %v", lr["sessions"])
	}
	if len(sess) != 0 {
		t.Fatalf("sessions not empty: %v", sess)
	}
	if _, ok := lr["session_urls"].(map[string]any); !ok {
		t.Fatalf("session_urls not object: %v", lr["session_urls"])
	}

	// create 201
	body := `{"name":"hsess","argv":["/bin/sh","-c","sleep 30"]}`
	resp2, err := http.Post(srv.URL+"/api/termsvc/sessions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != 201 {
		t.Fatalf("create status = %d, want 201", resp2.StatusCode)
	}

	// create 400 without name
	resp3, err := http.Post(srv.URL+"/api/termsvc/sessions", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp3.Body.Close()
	if resp3.StatusCode != 400 {
		t.Fatalf("create no-name status = %d, want 400", resp3.StatusCode)
	}

	// create bad body
	resp4, err := http.Post(srv.URL+"/api/termsvc/sessions", "application/json", strings.NewReader(`{bad`))
	if err != nil {
		t.Fatal(err)
	}
	resp4.Body.Close()
	if resp4.StatusCode != 400 {
		t.Fatalf("create bad body status = %d, want 400", resp4.StatusCode)
	}

	// create too many? skip, daemon default 64

	// delete 204 then 404
	req, _ := http.NewRequest("DELETE", srv.URL+"/api/termsvc/sessions/hsess", nil)
	resp5, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp5.Body.Close()
	if resp5.StatusCode != 204 {
		t.Fatalf("delete status = %d, want 204", resp5.StatusCode)
	}
	req2, _ := http.NewRequest("DELETE", srv.URL+"/api/termsvc/sessions/hsess", nil)
	resp6, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp6.Body.Close()
	if resp6.StatusCode != 404 {
		t.Fatalf("delete missing status = %d, want 404", resp6.StatusCode)
	}

	// capture
	// create session printing hello
	body2 := `{"name":"csess","argv":["/bin/sh","-c","printf hello; sleep 30"]}`
	resp7, _ := http.Post(srv.URL+"/api/termsvc/sessions", "application/json", strings.NewReader(body2))
	resp7.Body.Close()
	// poll for output to land on the screen
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r, err := http.Get(srv.URL + "/api/termsvc/sessions/csess/capture")
		if err == nil {
			var cr map[string]string
			json.NewDecoder(r.Body).Decode(&cr)
			r.Body.Close()
			if strings.Contains(cr["screen"], "hello") {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	resp8, err := http.Get(srv.URL + "/api/termsvc/sessions/csess/capture")
	if err != nil {
		t.Fatal(err)
	}
	defer resp8.Body.Close()
	if resp8.StatusCode != 200 {
		t.Fatalf("capture status = %d, want 200", resp8.StatusCode)
	}
	var cr map[string]string
	if err := json.NewDecoder(resp8.Body).Decode(&cr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cr["screen"], "hello") {
		t.Fatalf("capture screen missing hello: %q", cr["screen"])
	}

	// capture bad history
	resp9, err := http.Get(srv.URL + "/api/termsvc/sessions/csess/capture?history=abc")
	if err != nil {
		t.Fatal(err)
	}
	resp9.Body.Close()
	if resp9.StatusCode != 400 {
		t.Fatalf("capture bad history status = %d, want 400", resp9.StatusCode)
	}

	// capture missing
	resp10, err := http.Get(srv.URL + "/api/termsvc/sessions/nope/capture")
	if err != nil {
		t.Fatal(err)
	}
	resp10.Body.Close()
	if resp10.StatusCode != 404 {
		t.Fatalf("capture missing status = %d, want 404", resp10.StatusCode)
	}

	// 429 too many sessions: create up to cap? daemon default 64; not needed
	_ = c
}

func TestSessionsListIncludesInfo(t *testing.T) {
	sock := startTermDaemon(t)
	staticDir := staticDirForBuild(t)
	cfg := config.TermsvcConfig{StaticDir: staticDir, SocketPath: sock}
	h, err := termsvc.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/termsvc/sessions")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("list status = %d, want 200", resp.StatusCode)
	}
	var empty map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&empty); err != nil {
		t.Fatal(err)
	}
	var emptyInfo map[string]proto.SessionInfo
	if err := json.Unmarshal(empty["session_info"], &emptyInfo); err != nil {
		t.Fatalf("session_info is not an object: %s", empty["session_info"])
	}
	if len(emptyInfo) != 0 {
		t.Fatalf("session_info not empty: %v", emptyInfo)
	}

	name := "infosess"
	argv := []string{"/bin/sh", "-c", "sleep 30"}
	body := `{"name":"` + name + `","argv":["/bin/sh","-c","sleep 30"],"cols":90,"rows":30}`
	createResp, err := http.Post(srv.URL+"/api/termsvc/sessions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	createResp.Body.Close()
	if createResp.StatusCode != 201 {
		t.Fatalf("create status = %d, want 201", createResp.StatusCode)
	}

	resp2, err := http.Get(srv.URL + "/api/termsvc/sessions")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var lr map[string]json.RawMessage
	if err := json.NewDecoder(resp2.Body).Decode(&lr); err != nil {
		t.Fatal(err)
	}
	var info map[string]proto.SessionInfo
	if err := json.Unmarshal(lr["session_info"], &info); err != nil {
		t.Fatalf("session_info is not an object: %s", lr["session_info"])
	}
	got, ok := info[name]
	if !ok {
		t.Fatalf("session_info missing %q: %v", name, info)
	}
	if !reflect.DeepEqual(got.Command, argv) {
		t.Fatalf("command = %v, want %v", got.Command, argv)
	}
	if got.Dead {
		t.Fatal("live session reported dead")
	}
	if got.Cols <= 0 || got.Rows <= 0 {
		t.Fatalf("size = %dx%d, want non-zero", got.Cols, got.Rows)
	}
}

func TestTermsvcCreateTooManySessions(t *testing.T) {
	sock := startTermDaemonWithCap(t, 1)
	c, err := client.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	staticDir := staticDirForBuild(t)
	cfg := config.TermsvcConfig{StaticDir: staticDir, SocketPath: sock}
	h, err := termsvc.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	body := `{"name":"s1","argv":["/bin/sh","-c","sleep 30"]}`
	resp, err := http.Post(srv.URL+"/api/termsvc/sessions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("first create status = %d, want 201", resp.StatusCode)
	}

	body2 := `{"name":"s2","argv":["/bin/sh","-c","sleep 30"]}`
	resp2, err := http.Post(srv.URL+"/api/termsvc/sessions", "application/json", strings.NewReader(body2))
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != 429 {
		t.Fatalf("second create status = %d, want 429", resp2.StatusCode)
	}
}
