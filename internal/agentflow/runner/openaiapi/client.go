package openaiapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// message is one chat-completions message. Content is a pointer so an
// assistant turn that only calls tools can carry a null content.
type message struct {
	Role    string  `json:"role"`
	Content *string `json:"content"`
	// ReasoningContent is what a reasoning model thought before this message; Beam
	// refuses the next request unless every earlier assistant message carries it back.
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	ToolCalls        []wireCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
}

type wireCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

func str(s string) *string { return &s }

type chatRequest struct {
	Model       string    `json:"model"`
	Messages    []message `json:"messages"`
	Tools       []toolDef `json:"tools,omitempty"`
	Temperature float64   `json:"temperature"`
	TopP        float64   `json:"top_p"`
}

type chatResponse struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content          *string    `json:"content"`
			ReasoningContent string     `json:"reasoning_content"`
			ToolCalls        []wireCall `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int64 `json:"prompt_tokens"`
		CompletionTokens int64 `json:"completion_tokens"`
		TotalTokens      int64 `json:"total_tokens"`
	} `json:"usage"`
}

var contextWordsRE = regexp.MustCompile(`(?i)context.{0,12}(length|window)|maximum context|too many tokens|prompt is too long`)

// complete sends one chat-completions call. A failure comes back as a
// *runner.Error already classified; the key is redacted from every message.
func (a *Adapter) complete(ctx context.Context, url, key string, body chatRequest) (*chatResponse, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, &runner.Error{Class: runner.ErrCrash, Msg: "encode request: " + err.Error(), Cause: err}
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, &runner.Error{Class: runner.ErrCrash, Msg: "build request: " + redact(err.Error(), key), Cause: err}
	}
	hreq.Header.Set("Content-Type", "application/json")
	if key != "" {
		hreq.Header.Set("Authorization", "Bearer "+key)
	}
	client := a.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(hreq)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &runner.Error{Class: runner.ErrUnreachable, Msg: redact(err.Error(), key), Cause: errors.New(redact(err.Error(), key))}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &runner.Error{Class: runner.ErrUnreachable, Msg: "read response: " + redact(err.Error(), key), Cause: err}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, httpError(resp.StatusCode, data, key)
	}
	var out chatResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, &runner.Error{Class: runner.ErrCrash, Msg: "response is not chat-completions JSON: " + err.Error(), Cause: err}
	}
	if len(out.Choices) == 0 {
		return nil, &runner.Error{Class: runner.ErrCrash, Msg: "response has no choices"}
	}
	return &out, nil
}

// httpError classifies a non-200 reply. The provider's own message is kept,
// because the engine reads the renewal time of a rate limit out of it.
func httpError(status int, body []byte, key string) error {
	msg := providerMessage(body)
	msg = redact(msg, key)
	text := fmt.Sprintf("HTTP %d: %s", status, msg)
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &runner.Error{Class: runner.ErrCredentialRejected, Msg: text}
	case status == http.StatusTooManyRequests || status == http.StatusPaymentRequired:
		return &runner.Error{Class: runner.ErrRateLimit, Msg: text}
	case status == http.StatusRequestEntityTooLarge || (status == http.StatusBadRequest && contextWordsRE.MatchString(msg)):
		return &runner.Error{Class: runner.ErrContext, Msg: text}
	case status == http.StatusRequestTimeout || status >= 500:
		return &runner.Error{Class: runner.ErrUnreachable, Msg: text}
	}
	return &runner.Error{Class: runner.ErrCrash, Msg: text}
}

// providerMessage extracts error.message from an OpenAI-style error body and
// falls back to the start of the raw body.
func providerMessage(body []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &e) == nil {
		if e.Error.Message != "" {
			return e.Error.Message
		}
		if e.Message != "" {
			return e.Message
		}
	}
	s := strings.TrimSpace(string(body))
	if len(s) > 400 {
		s = s[:400] + "..."
	}
	return s
}

// redact removes the API key from text that may be logged or returned.
func redact(s, key string) string {
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "[redacted]")
}
