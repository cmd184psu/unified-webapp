package sshproxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"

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
