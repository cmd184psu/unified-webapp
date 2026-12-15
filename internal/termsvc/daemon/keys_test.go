package daemon

import (
	"bytes"
	"testing"
)

func TestKeyTable(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want []byte
	}{
		{"Enter key", "Enter", []byte{0x0D}},
		{"Escape key", "Escape", []byte{0x1B}},
		{"C-c key", "C-c", []byte{0x03}},
		{"Tab key", "Tab", []byte{0x09}},
		{"BSpace key", "BSpace", []byte{0x7F}},
		{"Space key", "Space", []byte{0x20}},
		{"Up arrow", "Up", []byte{0x1B, 0x5B, 0x41}},
		{"Down arrow", "Down", []byte{0x1B, 0x5B, 0x42}},
		{"Left arrow", "Left", []byte{0x1B, 0x5B, 0x44}},
		{"Right arrow", "Right", []byte{0x1B, 0x5B, 0x43}},
		{"Home key", "Home", []byte{0x1B, 0x5B, 0x48}},
		{"End key", "End", []byte{0x1B, 0x5B, 0x46}},
		{"DC key", "DC", []byte{0x1B, 0x5B, 0x57}},
		{"PageUp key", "PageUp", []byte{0x1B, 0x5B, 0x35, 0x7E}},
		{"PageDown key", "PageDown", []byte{0x1B, 0x5B, 0x36, 0x7E}},
		{"C-a key", "C-a", []byte{0x01}},
		{"C-e key", "C-e", []byte{0x05}},
		{"C-l key", "C-l", []byte{0x0C}},
		{"C-d key", "C-d", []byte{0x04}},
		{"C-z key", "C-z", []byte{0x1A}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Key(tt.key)
			if !bytes.Equal(got, tt.want) {
				t.Errorf("Key(%q) = %v, want %v", tt.key, got, tt.want)
			}
		})
	}
}

func TestKeyUnknownReturnsNil(t *testing.T) {
	if got := Key("UnknownKey"); got != nil {
		t.Errorf("Key(%q) = %v, want nil", "UnknownKey", got)
	}
}
