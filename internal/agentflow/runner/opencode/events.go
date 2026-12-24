package opencode

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// rawEvent is the part of an `opencode run --format json` line the adapter
// reads (spike S5). Every other field is ignored.
type rawEvent struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionID"`
	Part      struct {
		Text   string `json:"text"`
		Reason string `json:"reason"`
		Tokens struct {
			Total  int64 `json:"total"`
			Input  int64 `json:"input"`
			Output int64 `json:"output"`
		} `json:"tokens"`
	} `json:"part"`
	Error struct {
		Name string          `json:"name"`
		Data json.RawMessage `json:"data"`
		// opencode 2.x shape: {"type":"provider.rate-limit","message":...,"status":429}
		Type    string          `json:"type"`
		Message json.RawMessage `json:"message"`
		Status  int             `json:"status"`
	} `json:"error"`
}

// outcome is what a stream of events says, before the exit status is known.
type outcome struct {
	events     []runner.Event
	final      string
	usage      runner.Usage
	sawUsage   bool
	sessionID  string
	lastReason string
	lastTotal  int64 // tokens in the context at the last step
	hasError   bool
	errMessage string
	errClass   runner.ErrClass
}

// parseStream reads JSONL events from r until EOF. raw, when non-nil, gets
// each line with credential rejection diagnostics removed; onEvent, when non-nil, gets each parsed event as it
// arrives. A line that is not JSON is kept as an event of type "raw" so the log
// stays complete.
func parseStream(r io.Reader, raw io.Writer, onEvent func(runner.Event), keys ...string) (*outcome, error) {
	o := &outcome{}
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			ev := o.add(trimmed, keys...)
			if raw != nil {
				if _, werr := raw.Write(append(append([]byte(nil), ev.Raw...), '\n')); werr != nil {
					return o, werr
				}
			}
			if onEvent != nil {
				onEvent(ev)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return o, nil
			}
			return o, err
		}
	}
}

func (o *outcome) add(line []byte, keys ...string) runner.Event {
	ev := runner.Event{Type: "raw", Raw: line}
	var re rawEvent
	if json.Unmarshal(line, &re) != nil || re.Type == "" {
		if containsCredential(string(line), keys) {
			ev.Raw = []byte("provider diagnostic redacted")
		}
		o.events = append(o.events, ev)
		return ev
	}
	ev.Type = re.Type
	if re.SessionID != "" {
		o.sessionID = re.SessionID
	}
	switch re.Type {
	case "text":
		ev.Text = re.Part.Text
		o.final = re.Part.Text
	case "step_finish":
		o.lastReason = re.Part.Reason
		o.lastTotal = re.Part.Tokens.Total
		o.sawUsage = true
		o.usage.InputTokens += re.Part.Tokens.Input
		o.usage.OutputTokens += re.Part.Tokens.Output
		o.usage.TotalTokens += re.Part.Tokens.Total
	case "error":
		// Providers may supply opaque data or a non-string message. Decode
		// diagnostics independently so they cannot hide a typed HTTP status.
		var data struct {
			Message    json.RawMessage `json:"message"`
			StatusCode int             `json:"statusCode"`
		}
		_ = json.Unmarshal(re.Error.Data, &data)
		_ = json.Unmarshal(data.Message, &ev.Text)
		if ev.Text == "" {
			_ = json.Unmarshal(re.Error.Message, &ev.Text)
		}
		if ev.Text == "" {
			ev.Text = re.Error.Name
		}
		if ev.Text == "" {
			ev.Text = re.Error.Type
		}
		o.hasError = true
		if o.errClass != runner.ErrCredentialRejected {
			o.errClass = re.failureClass(data.StatusCode, ev.Text)
		}
		if o.errClass == runner.ErrCredentialRejected {
			ev.Text = "backend credential rejected"
			ev.Raw = []byte(`{"type":"error","error":{"message":"backend credential rejected"}}`)
		} else if containsCredential(string(line), keys) || containsCredential(ev.Text, keys) {
			ev.Text = "provider diagnostic redacted"
			ev.Raw = []byte(`{"type":"error","error":{"message":"provider diagnostic redacted"}}`)
		}
		o.errMessage = ev.Text
	}
	o.events = append(o.events, ev)
	return ev
}

func containsCredential(text string, keys []string) bool {
	for _, key := range keys {
		if key != "" && strings.Contains(text, key) {
			return true
		}
	}
	return false
}

// Match provider diagnostics, never assistant text or tool output.
var credentialDiagnostic = regexp.MustCompile(`(?i)\b(?:invalid[ _-]api[ _-]key|incorrect api key|invalid x-api-key|authentication failed|invalid authentication|invalid credentials|401 unauthorized|(?:authentication )?credentials (?:were )?rejected|api key (?:is )?(?:invalid|not valid|rejected|expired))\b`)

// A provider that is out of credit says so with 402 or a quota message rather than 429.
var quotaMessage = regexp.MustCompile(`(?i)insufficient[ _-]quota|exceeded your current quota|out of (credits|usage)|usage limit`)

// failureClass uses provider status and error text before redaction.
func (re rawEvent) failureClass(status int, message string) runner.ErrClass {
	if status == 0 {
		status = re.Error.Status
	}
	switch {
	case status == 401 || re.Error.Name == "ProviderAuthError" || re.Error.Type == "provider.auth" || re.Error.Type == "authentication_error" || credentialDiagnostic.MatchString(message):
		return runner.ErrCredentialRejected
	case status == 429 || status == 402 || (status == 0 && re.Error.Type == "provider.rate-limit") || quotaMessage.MatchString(message):
		return runner.ErrRateLimit
	case status == 0 && strings.Contains(message, "Cannot connect"):
		return runner.ErrUnreachable
	}
	return runner.ErrCrash
}

func (o *outcome) usagePtr() *runner.Usage {
	if !o.sawUsage {
		return nil
	}
	u := o.usage
	return &u
}
