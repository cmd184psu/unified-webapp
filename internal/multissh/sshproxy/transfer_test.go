package sshproxy

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/pkg/sftp"
	"testing"
)

func TestProgressWriter_ReportsCumulativeBytesAcrossWrites(t *testing.T) {
	var out bytes.Buffer
	got := make([]int64, 0, 2)
	w := &progressWriter{
		ctx: context.Background(),
		w:   &out,
		progress: func(v int64) {
			got = append(got, v)
		},
	}

	if _, err := w.Write([]byte("abc")); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if _, err := w.Write([]byte("de")); err != nil {
		t.Fatalf("second write: %v", err)
	}

	if out.String() != "abcde" {
		t.Fatalf("unexpected output: %q", out.String())
	}
	if len(got) != 2 || got[0] != 3 || got[1] != 5 {
		t.Fatalf("unexpected progress updates: %#v", got)
	}
}

func TestProgressWriter_ContextCancellationStopsWrite(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	w := &progressWriter{
		ctx:      ctx,
		w:        &bytes.Buffer{},
		progress: func(int64) {},
	}

	_, err := w.Write([]byte("x"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context canceled, got %v", err)
	}
}

// Each case uses a fresh in-process SFTP server and its own remote directory.
func TestUploadSFTPPublication(t *testing.T) {
	for _, tc := range []struct {
		name      string
		failure   string
		existing  bool
		wantError bool
	}{
		{"write failure", "write", true, true},
		{"close failure", "close", true, true},
		{"publish failure", "publish", true, true},
		{"unsupported replacement", "unsupported", true, true},
		{"overwrite", "", true, false},
		{"new destination", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.existing {
				if err := os.WriteFile(filepath.Join(dir, "destination"), []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			fixture := &publicationFixture{dir: dir, failure: tc.failure}
			serverConn, clientConn := net.Pipe()
			server := sftp.NewRequestServer(serverConn, sftp.Handlers{FilePut: fixture, FileCmd: fixture})
			done := make(chan struct{})
			go func() { defer close(done); _ = server.Serve() }()
			client, err := sftp.NewClientPipe(clientConn, clientConn)
			if err != nil {
				t.Fatal(err)
			}
			err = uploadSFTP(context.Background(), client, strings.NewReader("replacement"), "/destination", nil)
			_ = client.Close()
			<-done
			if (err != nil) != tc.wantError {
				t.Fatalf("upload error = %v, want error %v", err, tc.wantError)
			}
			data, err := os.ReadFile(filepath.Join(dir, "destination"))
			if err != nil {
				t.Fatal(err)
			}
			want := "replacement"
			if tc.wantError {
				want = "original"
			}
			if string(data) != want {
				t.Fatalf("destination = %q, want %q", data, want)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Name() != "destination" {
				t.Fatalf("remote files = %v", entries)
			}
		})
	}
}

type publicationFixture struct{ dir, failure string }

func (f *publicationFixture) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	flags := r.Pflags()
	if !flags.Creat || !flags.Excl {
		return nil, errors.New("temporary file must be created exclusively")
	}
	file, err := os.OpenFile(filepath.Join(f.dir, path.Base(r.Filepath)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	return &publicationFile{File: file, failure: f.failure}, nil
}

func (f *publicationFixture) Filecmd(r *sftp.Request) error {
	if r.Method == "Remove" {
		return os.Remove(filepath.Join(f.dir, path.Base(r.Filepath)))
	}
	return errors.New("unexpected command")
}

func (f *publicationFixture) PosixRename(r *sftp.Request) error {
	switch f.failure {
	case "publish":
		return errors.New("injected publish failure")
	case "unsupported":
		return sftp.ErrSSHFxOpUnsupported
	}
	return os.Rename(filepath.Join(f.dir, path.Base(r.Filepath)), filepath.Join(f.dir, path.Base(r.Target)))
}

type publicationFile struct {
	*os.File
	failure string
}

func (f *publicationFile) WriteAt(p []byte, offset int64) (int, error) {
	if f.failure == "write" {
		return 0, errors.New("injected write failure")
	}
	return f.File.WriteAt(p, offset)
}
func (f *publicationFile) Close() error {
	err := f.File.Close()
	if f.failure == "close" {
		return errors.New("injected close failure")
	}
	return err
}

// transportFixture is a fresh SSH/SFTP server for each cancellation scenario.
type transportFixture struct {
	publicationFixture
	mode    string
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (f *transportFixture) Filelist(*sftp.Request) (sftp.ListerAt, error) {
	f.once.Do(func() { close(f.started) })
	<-f.release
	return nil, errors.New("listing released")
}

func (f *transportFixture) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	w, err := f.publicationFixture.Filewrite(r)
	if err != nil {
		return nil, err
	}
	return &transportWriter{WriterAt: w, fixture: f}, nil
}

type transportWriter struct {
	io.WriterAt
	fixture *transportFixture
}

func (w *transportWriter) WriteAt(p []byte, off int64) (int, error) {
	if w.fixture.mode == "write" {
		w.fixture.once.Do(func() { close(w.fixture.started) })
		<-w.fixture.release
	} else if w.fixture.mode == "slow" {
		time.Sleep(400 * time.Millisecond)
	}
	return w.WriterAt.WriteAt(p, off)
}
func (w *transportWriter) Close() error { return w.WriterAt.(io.Closer).Close() }

func startTransportFixture(t *testing.T, mode string) (ConnectParams, *transportFixture, <-chan struct{}) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &transportFixture{publicationFixture: publicationFixture{dir: t.TempDir()}, mode: mode, started: make(chan struct{}), release: make(chan struct{})}
	closed := make(chan struct{})
	var first sync.Once
	t.Cleanup(func() { close(f.release); _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				if mode == "handshake" {
					f.once.Do(func() { close(f.started) })
					_, _ = io.Copy(io.Discard, conn)
					_ = conn.Close()
					first.Do(func() { close(closed) })
					return
				}
				serverConn, channels, requests, err := ssh.NewServerConn(conn, config)
				if err != nil {
					_ = conn.Close()
					return
				}
				go ssh.DiscardRequests(requests)
				go func() { _ = serverConn.Wait(); first.Do(func() { close(closed) }) }()
				for channel := range channels {
					if channel.ChannelType() != "session" {
						_ = channel.Reject(ssh.UnknownChannelType, "session only")
						continue
					}
					ch, reqs, err := channel.Accept()
					if err != nil {
						continue
					}
					go func() {
						for req := range reqs {
							if mode == "setup" {
								f.once.Do(func() { close(f.started) })
								<-f.release
								return
							}
							if req.Type != "subsystem" || string(req.Payload) != "\x00\x00\x00\x04sftp" {
								_ = req.Reply(false, nil)
								continue
							}
							_ = req.Reply(true, nil)
							server := sftp.NewRequestServer(ch, sftp.Handlers{FilePut: f, FileCmd: f, FileList: f})
							_ = server.Serve()
							_ = server.Close()
						}
					}()
				}
			}()
		}
	}()
	addr := listener.Addr().(*net.TCPAddr)
	return ConnectParams{Host: "127.0.0.1", Port: addr.Port, User: "test", Password: NewSecret("test")}, f, closed
}

func TestTransportCancellation(t *testing.T) {
	for _, mode := range []string{"handshake", "setup", "listing", "write"} {
		t.Run(mode, func(t *testing.T) {
			p, fixture, closed := startTransportFixture(t, mode)
			local := filepath.Join(t.TempDir(), "source")
			if err := os.WriteFile(local, []byte("contents"), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			result := make(chan error, 1)
			go func() {
				transfer := SFTPTransferrer{Timeout: time.Second}
				if mode == "listing" {
					_, _, err := transfer.ListDir(ctx, p, "/")
					result <- err
					return
				}
				result <- transfer.Transfer(ctx, p, local, "/destination", nil)
			}()
			select {
			case <-fixture.started:
			case <-time.After(3 * time.Second):
				t.Fatal("operation did not start")
			}
			cancel()
			select {
			case err := <-result:
				if err == nil {
					t.Fatal("expected cancellation error")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("operation did not return")
			}
			select {
			case <-closed:
			case <-time.After(3 * time.Second):
				t.Fatal("connection remained open")
			}
			if mode == "write" {
				entries, err := os.ReadDir(fixture.dir)
				if err != nil || len(entries) != 0 {
					t.Fatalf("temporary files remain: %v, %v", entries, err)
				}
			}
		})
	}
}

func TestTransferOutlivesHandshakeDeadline(t *testing.T) {
	p, fixture, _ := startTransportFixture(t, "slow")
	local := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(local, []byte("contents"), 0600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := (SFTPTransferrer{Timeout: 200 * time.Millisecond}).Transfer(context.Background(), p, local, "/destination", nil); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) <= 200*time.Millisecond {
		t.Fatal("transfer did not outlast handshake deadline")
	}
	data, err := os.ReadFile(filepath.Join(fixture.dir, "destination"))
	if err != nil || string(data) != "contents" {
		t.Fatalf("destination = %q, %v", data, err)
	}
}

func TestHandshakeDeadline(t *testing.T) {
	p, _, closed := startTransportFixture(t, "handshake")
	start := time.Now()
	_, _, err := (SFTPTransferrer{Timeout: 200 * time.Millisecond}).ListDir(context.Background(), p, "/")
	if err == nil {
		t.Fatal("expected handshake timeout")
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("handshake deadline did not bound return")
	}
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("connection remained open")
	}
}
