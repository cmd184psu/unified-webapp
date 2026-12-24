package history

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"
)

type Entry struct {
	URL        string `json:"url"`
	OutputFile string `json:"output_file"`
	ShowName   string `json:"show_name"`
	Mode       string `json:"mode"`
}

type Log struct {
	path   string
	mu     sync.Mutex
	byURL  map[string]*Entry
	rename func(string, string) error
}

func Open(path string) (*Log, error) {
	l := &Log{path: path, byURL: make(map[string]*Entry), rename: os.Rename}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return l, nil
		}
		return nil, err
	}

	var entries []Entry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	for i := range entries {
		l.byURL[entries[i].URL] = &entries[i]
	}
	return l, nil
}

// Lookup returns the prior entry for a URL, or nil if unseen.
func (l *Log) Lookup(url string) *Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.byURL[url]
}

// Record saves a completed download to the history file.
func (l *Log) Record(e Entry) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	candidate := make(map[string]*Entry, len(l.byURL)+1)
	for url, entry := range l.byURL {
		candidate[url] = entry
	}
	candidate[e.URL] = &e

	entries := make([]Entry, 0, len(candidate))
	for _, v := range candidate {
		entries = append(entries, *v)
	}

	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(l.path), ".history-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0644); err != nil {
		f.Close()
		return err
	}
	n, writeErr := f.Write(data)
	if writeErr == nil && n != len(data) {
		writeErr = io.ErrShortWrite
	}
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := l.rename(f.Name(), l.path); err != nil {
		return err
	}
	l.byURL = candidate
	return nil
}
