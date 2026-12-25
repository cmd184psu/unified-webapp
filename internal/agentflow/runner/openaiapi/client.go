package openaiapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"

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
	Model         string         `json:"model"`
	Messages      []message      `json:"messages"`
	Tools         []toolDef      `json:"tools,omitempty"`
	Temperature   float64        `json:"temperature"`
	TopP          float64        `json:"top_p"`
	Stream        bool           `json:"stream,omitempty"`
	StreamOptions *streamOptions `json:"stream_options,omitempty"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type chatMessage struct {
	Content          *string    `json:"content"`
	ReasoningContent string     `json:"reasoning_content"`
	ToolCalls        []wireCall `json:"tool_calls"`
}

type chatChoice struct {
	FinishReason string      `json:"finish_reason"`
	Message      chatMessage `json:"message"`
}

type chatUsage struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
}

type chatResponse struct {
	Choices []chatChoice `json:"choices"`
	Usage   chatUsage    `json:"usage"`
}

var contextWordsRE = regexp.MustCompile(`(?i)context.{0,12}(length|window)|maximum context|too many tokens|prompt is too long`)

// noStreamHosts remembers, for the life of the process, the hosts that
// answered a stream request with HTTP 400 saying streaming is unsupported.
var noStreamHosts sync.Map

func hostKey(rawURL string) string {
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	return rawURL
}

// streamSink receives what a streaming reply produces while it is read: the
// first body byte and each new reasoning or text piece.
type streamSink struct {
	onFirst func()
	onDelta func(kind, text string)
}

// complete sends one chat-completions call. A failure comes back as a
// *runner.Error already classified; the key is redacted from every message.
func (a *Adapter) complete(ctx context.Context, url, key string, body chatRequest) (*chatResponse, error) {
	return a.completeWith(ctx, url, key, body, nil)
}

// completeWith is complete with a sink that observes the reply while it arrives.
func (a *Adapter) completeWith(ctx context.Context, url, key string, body chatRequest, sink *streamSink) (*chatResponse, error) {
	if body.Stream {
		if _, skip := noStreamHosts.Load(hostKey(url)); skip {
			body.Stream = false
			body.StreamOptions = nil
		} else if body.StreamOptions == nil {
			body.StreamOptions = &streamOptions{IncludeUsage: true}
		}
	}
	for {
		out, retryPlain, err := a.completeOnce(ctx, url, key, body, sink)
		if retryPlain {
			noStreamHosts.Store(hostKey(url), true)
			body.Stream = false
			body.StreamOptions = nil
			continue
		}
		return out, err
	}
}

func (a *Adapter) completeOnce(ctx context.Context, url, key string, body chatRequest, sink *streamSink) (*chatResponse, bool, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, false, &runner.Error{Class: runner.ErrCrash, Msg: "encode request: " + err.Error(), Cause: err}
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, false, &runner.Error{Class: runner.ErrCrash, Msg: "build request: " + redact(err.Error(), key), Cause: err}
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
			return nil, false, ctx.Err()
		}
		return nil, false, &runner.Error{Class: runner.ErrUnreachable, Msg: redact(err.Error(), key), Cause: errors.New(redact(err.Error(), key))}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, rerr := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		if rerr != nil {
			if ctx.Err() != nil {
				return nil, false, ctx.Err()
			}
			return nil, false, &runner.Error{Class: runner.ErrUnreachable, Msg: "read response: " + redact(rerr.Error(), key), Cause: rerr}
		}
		if body.Stream && resp.StatusCode == http.StatusBadRequest && strings.Contains(strings.ToLower(string(data)), "stream") {
			return nil, true, nil
		}
		return nil, false, httpError(resp.StatusCode, data, key)
	}
	if !body.Stream {
		var onFirst func()
		if sink != nil {
			onFirst = sink.onFirst
		}
		cr := &countingReader{r: resp.Body, onFirst: onFirst}
		data, rerr := io.ReadAll(io.LimitReader(cr, 32<<20))
		if rerr != nil {
			if ctx.Err() != nil {
				return nil, false, ctx.Err()
			}
			return nil, false, &runner.Error{Class: runner.ErrUnreachable, Msg: "read response: " + redact(rerr.Error(), key), Cause: rerr}
		}
		out, perr := parseChatResponse(data)
		return out, false, perr
	}
	var onFirst func()
	if sink != nil {
		onFirst = sink.onFirst
	}
	cr := &countingReader{r: resp.Body, onFirst: onFirst}
	br := bufio.NewReader(cr)
	isJSON := false
	for {
		b, rerr := br.ReadByte()
		if rerr != nil {
			if ctx.Err() != nil {
				return nil, false, ctx.Err()
			}
			if rerr == io.EOF {
				return nil, false, &runner.Error{Class: runner.ErrUnreachable, Msg: fmt.Sprintf("stream ended after %d bytes without [DONE] or finish_reason", cr.n)}
			}
			return nil, false, &runner.Error{Class: runner.ErrUnreachable, Msg: fmt.Sprintf("stream read failed after %d bytes: %s", cr.n, redact(rerr.Error(), key)), Cause: rerr}
		}
		if b == ' ' || b == '\n' || b == '\r' || b == '\t' {
			continue
		}
		isJSON = b == '{'
		_ = br.UnreadByte()
		break
	}
	if isJSON {
		data, rerr := io.ReadAll(br)
		if rerr != nil {
			if ctx.Err() != nil {
				return nil, false, ctx.Err()
			}
			return nil, false, &runner.Error{Class: runner.ErrUnreachable, Msg: fmt.Sprintf("stream read failed after %d bytes: %s", cr.n, redact(rerr.Error(), key)), Cause: rerr}
		}
		out, perr := parseChatResponse(data)
		return out, false, perr
	}
	out, serr := readSSE(ctx, br, cr, key, sink)
	return out, false, serr
}

func parseChatResponse(data []byte) (*chatResponse, error) {
	var out chatResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, &runner.Error{Class: runner.ErrCrash, Msg: "response is not chat-completions JSON: " + err.Error(), Cause: err}
	}
	if len(out.Choices) == 0 {
		return nil, &runner.Error{Class: runner.ErrCrash, Msg: "response has no choices"}
	}
	return &out, nil
}

type countingReader struct {
	r       io.Reader
	n       int64
	onFirst func()
	fired   bool
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if n > 0 && !c.fired && c.onFirst != nil {
		c.fired = true
		c.onFirst()
	}
	return n, err
}

type streamChunk struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Delta        struct {
			Content          *string `json:"content"`
			ReasoningContent string  `json:"reasoning_content"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
	} `json:"choices"`
	Usage *chatUsage `json:"usage"`
}

type streamCall struct {
	id, typ, name string
	args          strings.Builder
}

func sseData(line string) (string, bool) {
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "data:") {
		return "", false
	}
	data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
	if data == "" {
		return "", false
	}
	return data, true
}

func readSSE(ctx context.Context, br *bufio.Reader, cr *countingReader, key string, sink *streamSink) (*chatResponse, error) {
	var content, reasoning strings.Builder
	var thinking circles
	contentSeen := false
	calls := map[int]*streamCall{}
	var finish string
	var usage chatUsage
	done := false
	for !done {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			if data, ok := sseData(line); ok {
				if data == "[DONE]" {
					done = true
				} else {
					var ch streamChunk
					if jerr := json.Unmarshal([]byte(data), &ch); jerr != nil {
						return nil, &runner.Error{Class: runner.ErrCrash, Msg: "stream chunk is not JSON: " + jerr.Error(), Cause: jerr}
					}
					if ch.Usage != nil {
						usage = *ch.Usage
					}
					for _, c := range ch.Choices {
						if c.FinishReason != "" {
							finish = c.FinishReason
						}
						if c.Delta.Content != nil {
							contentSeen = true
							content.WriteString(*c.Delta.Content)
							if sink != nil && *c.Delta.Content != "" {
								sink.onDelta("text", *c.Delta.Content)
							}
						}
						reasoning.WriteString(c.Delta.ReasoningContent)
						if sink != nil && c.Delta.ReasoningContent != "" {
							sink.onDelta("reasoning", c.Delta.ReasoningContent)
						}
						if thinking.add(c.Delta.ReasoningContent) {
							return cutOff(reasoning.String()), nil
						}
						for _, tc := range c.Delta.ToolCalls {
							acc := calls[tc.Index]
							if acc == nil {
								acc = &streamCall{}
								calls[tc.Index] = acc
							}
							if tc.ID != "" {
								acc.id = tc.ID
							}
							if tc.Type != "" {
								acc.typ = tc.Type
							}
							if tc.Function.Name != "" {
								acc.name = tc.Function.Name
							}
							acc.args.WriteString(tc.Function.Arguments)
						}
					}
				}
			}
		}
		if done {
			break
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err == io.EOF {
				if finish != "" {
					break
				}
				return nil, &runner.Error{Class: runner.ErrUnreachable, Msg: fmt.Sprintf("stream ended after %d bytes without [DONE] or finish_reason", cr.n)}
			}
			return nil, &runner.Error{Class: runner.ErrUnreachable, Msg: fmt.Sprintf("stream read failed after %d bytes: %s", cr.n, redact(err.Error(), key)), Cause: err}
		}
	}
	msg := chatMessage{ReasoningContent: reasoning.String()}
	if contentSeen {
		msg.Content = str(content.String())
	}
	if len(calls) > 0 {
		idx := make([]int, 0, len(calls))
		for i := range calls {
			idx = append(idx, i)
		}
		sort.Ints(idx)
		for _, i := range idx {
			c := calls[i]
			var wc wireCall
			wc.ID = c.id
			wc.Type = c.typ
			wc.Function.Name = c.name
			wc.Function.Arguments = c.args.String()
			msg.ToolCalls = append(msg.ToolCalls, wc)
		}
	}
	out := &chatResponse{
		Choices: []chatChoice{{FinishReason: finish, Message: msg}},
		Usage:   usage,
	}
	return out, nil
}

// cutOff is a reply that was stopped because the model thought in circles. How many tokens it took is not known.
func cutOff(reasoning string) *chatResponse {
	return &chatResponse{Choices: []chatChoice{{FinishReason: finishCircles, Message: chatMessage{ReasoningContent: reasoning}}}}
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
