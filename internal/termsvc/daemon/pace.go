package daemon

import "time"

// Pacing of what AgentFlow (or termctl) types into a session. A full-screen program such as
// Freebuff reads a burst of bytes as one pasted chunk: a newline inside it is text, not Enter,
// and a command typed a moment before the next text is glued to it. So text goes in as a few
// characters at a time, and anything written soon after a write waits for the line to settle.
// Input from an attached viewer (a person typing) is not paced: it arrives at human speed.
var (
	// sendChunkRunes is how many characters go in per write.
	sendChunkRunes = 6
	// sendChunkDelay is the pause between the writes of one text.
	sendChunkDelay = 12 * time.Millisecond
	// sendSettle is the least time between the end of one write and the start of the next.
	sendSettle = 120 * time.Millisecond
)

// settle waits until sendSettle has passed since the last write. The caller holds writeMu.
func (s *Session) settle() {
	if wait := sendSettle - time.Since(s.lastWrite); wait > 0 {
		time.Sleep(wait)
	}
}

// writePaced writes data, then records when. The caller holds writeMu.
func (s *Session) writePaced(data []byte) error {
	_, err := s.pty.Write(data)
	s.lastWrite = time.Now()
	return err
}

// typeText types text in chunks of sendChunkRunes characters, sendChunkDelay apart, never
// splitting a multi-byte character. The caller holds writeMu.
func (s *Session) typeText(text string) error {
	s.settle()
	runes := []rune(text)
	for i := 0; i < len(runes); i += sendChunkRunes {
		end := i + sendChunkRunes
		if end > len(runes) || sendChunkRunes <= 0 {
			end = len(runes)
		}
		if err := s.writePaced([]byte(string(runes[i:end]))); err != nil {
			return err
		}
		if end < len(runes) && sendChunkDelay > 0 {
			time.Sleep(sendChunkDelay)
		}
		if sendChunkRunes <= 0 {
			break
		}
	}
	return nil
}
