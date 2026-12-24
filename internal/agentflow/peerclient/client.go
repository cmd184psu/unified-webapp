// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package peerclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// HTTPError is a peer answer with a status >= 400. It is not retried: the
// request reached the peer and the peer refused it, so repeating it changes
// nothing. It carries the status and a bounded code, never the response body:
// the body is peer-supplied free text and must not travel on into an error
// string, a log line or an owner-facing response (AF-25 rework, S3).
type HTTPError struct {
	StatusCode int
	Code       string
	// Body is a bounded prefix of the peer's answer, kept only so a caller that
	// understands the peer protocol can read its structured refusal. It is peer
	// text: Error() never includes it and callers sanitise it before showing it.
	Body string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("peer answered %d (%s)", e.StatusCode, e.Code)
}

// peerErrorCode maps an HTTP status onto one of a few bounded codes.
func peerErrorCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "bad_request"
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusConflict:
		return "conflict"
	case http.StatusRequestEntityTooLarge:
		return "too_large"
	case http.StatusTooManyRequests:
		return "rate_limited"
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return "peer_unavailable"
	}
	if status >= 500 {
		return "server_error"
	}
	return "unexpected_status"
}

// breaker is one peer's circuit breaker. It is shared by every Client that
// names the same Peer, because callers build a fresh Client per request.
type breaker struct {
	mu        sync.Mutex
	failures  int
	openUntil time.Time
}

var sharedBreakers sync.Map // peer name -> *breaker

// breakerFor returns the shared breaker for peer, or nil when the client is
// not bound to a named peer (tests and one-off calls).
func breakerFor(peer string) *breaker {
	if peer == "" {
		return nil
	}
	v, _ := sharedBreakers.LoadOrStore(peer, &breaker{})
	return v.(*breaker)
}

// ResetBreakersForTest clears every shared breaker.
func ResetBreakersForTest() { sharedBreakers = sync.Map{} }

func (b *breaker) open() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if b.failures >= 5 && now.Before(b.openUntil) {
		return true
	}
	if now.After(b.openUntil) {
		b.failures = 0
	}
	return false
}

func (b *breaker) recordFailure() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures++
	if b.failures >= 5 {
		b.openUntil = time.Now().Add(30 * time.Second)
	}
}

func (b *breaker) recordSuccess() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures = 0
}

type Client struct {
	// Peer names the peer this client talks to. Clients with the same Peer
	// share one circuit breaker, so a caller that builds a Client per request
	// still trips it. Empty keeps the breaker local to the instance.
	Peer               string
	Timeout            time.Duration
	InsecureSkipVerify bool
	StatusReadLimit    int64 // when set, reject redirects and cap a status response

	local breaker
}

func (c *Client) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 30 * time.Second
}

func (c *Client) state() *breaker {
	if b := breakerFor(c.Peer); b != nil {
		return b
	}
	return &c.local
}

func (c *Client) circuitOpen() bool { return c.state().open() }

func (c *Client) recordFailure() { c.state().recordFailure() }

func (c *Client) recordSuccess() { c.state().recordSuccess() }

// ProtocolVersion is the peer wire protocol this build speaks. Version 2 is the
// one-key handshake: the accepting node mints the only key of the pair and sends
// it in the pair request, and the inviter answers with public material only. A
// node that still speaks 1 hands a live key back in its pair answer, so pairing
// with it is refused instead of trusted.
const ProtocolVersion = 2

type Load struct {
	OneMinute float64 `json:"1m"`
	Cores     int     `json:"cores"`
	FreeGB    float64 `json:"free_gb"`
}

// PeerBackend is one backend in a peer's status.
type PeerBackend struct {
	Name      string   `json:"name"`
	Slots     int      `json:"slots"`
	Running   int      `json:"running"`
	RestUntil []any    `json:"rest_until"`
	Models    []string `json:"models,omitempty"`
}

type PeerStatus struct {
	Protocol  int      `json:"protocol"`
	Node      string   `json:"node"`
	Build     string   `json:"build"`
	Schema    int      `json:"schema"`
	Time      int64    `json:"time"`
	Accepting bool     `json:"accepting"`
	Load      Load     `json:"load"`
	Backends  []any    `json:"backends"`
	Projects  []any    `json:"projects"`
	Delegable []string `json:"delegable"`
	// RestUntil maps "backend\x00model" to the epoch millisecond the peer's
	// last rate limit holds it until (AF-25). A node that uses the same
	// account applies the later of the two rests.
	RestUntil  map[string]int64 `json:"rest_until,omitempty"`
	Visibility *Visibility      `json:"visibility,omitempty"`
}

// DoOnce is Do without transport retries. A mutation whose first attempt may
// already have run (a seat nudge, for example) must not be sent again just
// because its reply was lost; the caller reconciles it with the same request
// id instead.
func (c *Client) DoOnce(ctx context.Context, method, url, key string, hostHeader string, body any, out any) error {
	if c.circuitOpen() {
		return fmt.Errorf("circuit open for peer %q", c.Peer)
	}
	err := c.doOnce(ctx, method, url, key, hostHeader, body, out)
	if err == nil {
		c.recordSuccess()
		return nil
	}
	c.recordFailure()
	return err
}

func (c *Client) Do(ctx context.Context, method, url, key string, hostHeader string, body any, out any) error {
	if c.circuitOpen() {
		return fmt.Errorf("circuit open for peer %q", c.Peer)
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
			}
		}
		err := c.doOnce(ctx, method, url, key, hostHeader, body, out)
		if err == nil {
			c.recordSuccess()
			return nil
		}
		lastErr = err
		var he *HTTPError
		if errors.As(err, &he) {
			// The peer answered; retrying a refusal cannot help.
			return err
		}
		if ctx.Err() != nil {
			break
		}
	}
	c.recordFailure()
	return lastErr
}

func (c *Client) doOnce(ctx context.Context, method, url, key string, hostHeader string, body any, out any) error {
	var r *http.Request
	var err error
	if body != nil {
		b, marshalErr := json.Marshal(body)
		if marshalErr != nil {
			return marshalErr
		}
		r, err = http.NewRequestWithContext(ctx, method, url, bytes.NewReader(b))
	} else {
		r, err = http.NewRequestWithContext(ctx, method, url, nil)
	}
	if err != nil {
		return err
	}
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	if hostHeader != "" {
		r.Host = hostHeader
	}
	r.Header.Set("Content-Type", "application/json")
	hc := &http.Client{Timeout: c.timeout()}
	if c.StatusReadLimit > 0 {
		hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	if c.InsecureSkipVerify {
		hc.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	}
	resp, err := hc.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if c.StatusReadLimit > 0 && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return &HTTPError{StatusCode: resp.StatusCode}
	}
	var bodyReader io.Reader = resp.Body
	if c.StatusReadLimit > 0 {
		bodyReader = io.LimitReader(resp.Body, c.StatusReadLimit+1)
	}
	data, err := io.ReadAll(bodyReader)
	if err != nil {
		return err
	}
	if c.StatusReadLimit > 0 && int64(len(data)) > c.StatusReadLimit {
		return errors.New("peer status response exceeds limit")
	}
	if resp.StatusCode >= 400 {
		// Drain a bounded prefix so the connection can be reused, then drop
		// it: the body is peer-supplied text and never becomes an error.
		prefix, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return &HTTPError{StatusCode: resp.StatusCode, Code: peerErrorCode(resp.StatusCode), Body: string(prefix)}
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// GetBounded streams one authenticated peer response within a total deadline.
// Redirects and arbitrary response bodies are excluded from the peer protocol.
func (c *Client) GetBounded(ctx context.Context, url, key, host string, dst io.Writer, max int64) error {
	if key == "" || max <= 0 {
		return errors.New("peer result request is incomplete")
	}
	if c.circuitOpen() {
		return errors.New("peer circuit is open")
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return errors.New("invalid peer endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Host = host
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	if c.InsecureSkipVerify {
		tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
		defer tr.CloseIdleConnections()
		client.Transport = tr
	}
	resp, err := client.Do(req)
	if err != nil {
		c.recordFailure()
		return errors.New("peer endpoint is unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &HTTPError{StatusCode: resp.StatusCode}
	}
	if resp.ContentLength > max {
		return errors.New("peer response exceeds its byte limit")
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, max+1))
	if err != nil || n > max {
		return errors.New("peer response could not be read within its byte limit")
	}
	c.recordSuccess()
	return nil
}
