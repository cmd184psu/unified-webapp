package seat

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// Limits of the notes that the next seat gets.
const (
	maxNotes      = 8 << 10
	maxNote       = 1500
	maxChatsAsked = 8 // how many of the newest chats of a seat are searched for the task
)

// wroteNoNotes stands for the notes of a model that used its tools and wrote nothing about it.
const wroteNoNotes = "(It had begun to work, but wrote nothing about it.)"

// savedMessage is one message of a chat as Freebuff saves it.
type savedMessage struct {
	Variant string          `json:"variant"`
	Content json.RawMessage `json:"content"`
	Blocks  []struct {
		Type    string          `json:"type"`
		Content json.RawMessage `json:"content"`
	} `json:"blocks"`
}

// keepNotes saves what a worker had found out when its seat was cut off, so that the next seat can go on from there.
func (a *Adapter) keepNotes(ctx context.Context, req runner.Request, fault error) {
	var re *runner.Error
	if fault == nil || req.Role != "worker" || errors.As(fault, &re) && re.Class == runner.ErrDetached {
		return
	}
	st, ok := readQueueState(req.StageDir)
	if !ok || st.Nudges == 0 {
		return
	}
	ctx = context.WithoutCancel(ctx)
	_, prof, err := a.profileForReq(ctx, req)
	if err != nil {
		return
	}
	notes, saved := a.chatNotes(ctx, req, prof)
	if !saved && st.Engaged {
		notes = a.screenNotes(ctx, st.Session)
	}
	if err := runner.KeepCutOffNotes(req.StageDir, notes); err != nil {
		tell(req, "seat.notes", "the notes of the cut-off work could not be kept: "+err.Error())
	}
}

// chatNotes are the last things the model wrote in the chat of this stage. saved is false for a seat whose program
// saves no chats where Freebuff does.
func (a *Adapter) chatNotes(ctx context.Context, req runner.Request, prof Profile) (notes string, saved bool) {
	if a.HomesRoot == nil {
		return "", false
	}
	root := a.HomesRoot(ctx)
	if root == "" {
		return "", false
	}
	chats := filepath.Join(root, a.seatHome(ctx, req, prof), ".config", "manicode", "projects", prof.TmuxSession, "chats")
	folders, err := os.ReadDir(chats) // sorted by name, which is the time
	if err != nil {
		return "", false
	}
	slices.Reverse(folders)
	for _, folder := range folders[:min(len(folders), maxChatsAsked)] {
		text, err := os.ReadFile(filepath.Join(chats, folder.Name(), "chat-messages.json"))
		if err == nil && strings.Contains(string(text), req.StageDir+"/") {
			return lastNotes(text), true
		}
	}
	return "", true
}

// lastNotes are the last texts of the model in a saved chat, the oldest first.
func lastNotes(chat []byte) string {
	var messages []savedMessage
	if json.Unmarshal(chat, &messages) != nil {
		return ""
	}
	var notes []string
	size, began := 0, false
	for _, m := range slices.Backward(messages) {
		began = began || m.Variant == "ai" && len(m.Blocks) > 0
		for _, b := range slices.Backward(m.Blocks) {
			var text string
			if m.Variant != "ai" || b.Type != "text" || json.Unmarshal(b.Content, &text) != nil {
				continue
			}
			if text = shorten(strings.TrimSpace(text), maxNote); text == "" {
				continue
			}
			if size += len(text); size > maxNotes {
				slices.Reverse(notes)
				return strings.Join(notes, "\n\n")
			}
			notes = append(notes, text)
		}
	}
	if len(notes) == 0 && began {
		return wroteNoNotes
	}
	slices.Reverse(notes)
	return strings.Join(notes, "\n\n")
}

// screenNotes is the text that a seat's screen still shows.
func (a *Adapter) screenNotes(ctx context.Context, session string) string {
	m, err := a.Mux(ctx)
	if err != nil {
		return ""
	}
	screen, err := m.Capture(ctx, session, 200)
	if err != nil {
		return ""
	}
	var lines []string
	for line := range strings.Lines(screen) {
		if line = strings.Trim(line, " \t\r\n│┃╭╮╰╯─▍▄"); line != "" {
			lines = append(lines, line)
		}
	}
	return shorten(strings.Join(lines, "\n"), maxNotes)
}

// shorten cuts a text at a whole character.
func shorten(text string, most int) string {
	if len(text) <= most {
		return text
	}
	for most > 0 && !utf8.RuneStart(text[most]) {
		most--
	}
	return text[:most] + " …"
}
