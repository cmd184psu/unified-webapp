package daemon

// keyMap maps key names to the byte sequences sent to the terminal.
// Each entry is a key name and its corresponding byte representation.
// For special keys that send escape sequences, the full sequence is included.
var keyMap = map[string][]byte{
	"Enter":    {0x0D},
	"Escape":   {0x1B},
	"C-c":      {0x03},
	"Tab":      {0x09},
	"BSpace":   {0x7F},
	"Space":    {0x20},
	"Up":       {0x1B, 0x5B, 0x41},
	"Down":     {0x1B, 0x5B, 0x42},
	"Left":     {0x1B, 0x5B, 0x44},
	"Right":    {0x1B, 0x5B, 0x43},
	"Home":     {0x1B, 0x5B, 0x31, 0x7E},
	"End":      {0x1B, 0x5B, 0x34, 0x7E},
	"DC":       {0x1B, 0x5B, 0x33, 0x7E},
	"PageUp":   {0x1B, 0x5B, 0x35, 0x7E},
	"PageDown": {0x1B, 0x5B, 0x36, 0x7E},
	"C-a":      {0x01},
	"C-e":      {0x05},
	"C-l":      {0x0C},
	"C-d":      {0x04},
	"C-z":      {0x1A},
}

// Key returns the byte sequence for the given key name.
// It returns nil if the key is not found.
func Key(name string) []byte {
	seq, ok := keyMap[name]
	if !ok {
		return nil
	}
	out := make([]byte, len(seq))
	copy(out, seq)
	return out
}
