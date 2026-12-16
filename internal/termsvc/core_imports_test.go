package termsvc_test

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/client"
	"cmd184psu/unified-webapp/internal/termsvc/daemon"
	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

func modulePath(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module "))
		}
	}
	t.Fatal("go.mod has no module line")
	return ""
}

func packageImports(t *testing.T, dir string) map[string][]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	fset := token.NewFileSet()
	imports := map[string][]string{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, spec := range file.Imports {
			imp, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", path, err)
			}
			imports[entry.Name()] = append(imports[entry.Name()], imp)
		}
	}
	return imports
}

func forbiddenImport(mod, imp string) bool {
	if imp != mod && !strings.HasPrefix(imp, mod+"/") {
		return false
	}
	allowed := []string{
		mod + "/internal/termsvc/daemon",
		mod + "/internal/termsvc/client",
		mod + "/internal/termsvc/proto",
	}
	for _, pkg := range allowed {
		if imp == pkg {
			return false
		}
	}
	return true
}

func TestCoreImportsAreStandalone(t *testing.T) {
	mod := modulePath(t)
	dirs := []string{"daemon", "client", "proto"}
	for _, dir := range dirs {
		imports := packageImports(t, dir)
		for file, list := range imports {
			for _, imp := range list {
				if forbiddenImport(mod, imp) {
					t.Errorf("%s/%s imports forbidden package %q", dir, file, imp)
				}
			}
		}
	}
}

func TestForbiddenImportCheck(t *testing.T) {
	mod := "cmd184psu/unified-webapp"
	cases := []struct {
		imp  string
		want bool
	}{
		{mod + "/internal/termsvc/proto", false},
		{mod + "/internal/agentflow/api", true},
		{mod + "/internal/multissh/sshproxy", true},
		{mod + "/internal/unified/x", true},
		{mod + "/internal/platform/config", true},
		{mod + "/internal/platform/middleware", true},
		{mod + "/internal/termsvc", true},
		{"github.com/example/pkg", false},
	}
	for _, c := range cases {
		if got := forbiddenImport(mod, c.imp); got != c.want {
			t.Errorf("forbiddenImport(%q) = %v, want %v", c.imp, got, c.want)
		}
	}
}

func startHandshakeDaemon(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ts")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "t.sock")
	d := daemon.New(sock, 0, 0)
	if err := d.Listen(sock); err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = d.Serve(context.Background()) }()
	t.Cleanup(func() { d.Close() })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c, err := client.Dial(sock)
		if err == nil {
			c.Close()
			return sock
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("daemon socket not ready")
	return ""
}

func TestHandshakeRefusesHigherClientVersion(t *testing.T) {
	sock := startHandshakeDaemon(t)
	c, err := client.DialVersion(sock, proto.ProtocolVersion+1)
	if err == nil {
		c.Close()
		t.Fatal("higher protocol version accepted, want refusal")
	}
	if !errors.Is(err, proto.ErrProtocolVersion) {
		t.Fatalf("higher version error = %v, want ErrProtocolVersion", err)
	}
	if !strings.Contains(err.Error(), "protocol version") {
		t.Fatalf("higher version error %q is not clear about protocol version", err.Error())
	}
}

func TestHandshakeAcceptsLowerClientVersion(t *testing.T) {
	sock := startHandshakeDaemon(t)
	lower := proto.ProtocolVersion - 1
	if lower < 0 {
		lower = 0
	}
	c, err := client.DialVersion(sock, lower)
	if err != nil {
		t.Fatalf("lower protocol version rejected: %v", err)
	}
	defer c.Close()
	sessions, err := c.List(context.Background(), "")
	if err != nil {
		t.Fatalf("list with lower version: %v", err)
	}
	if len(sessions) != 0 {
		t.Fatalf("sessions = %v, want empty", sessions)
	}
}
