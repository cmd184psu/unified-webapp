package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// providerLoginRaw calls a page route without using testing.T, so a test can run it in a goroutine.
func providerLoginRaw(e *env, method, path string) (int, []byte) {
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func providerLoginCall(t *testing.T, e *env, method, path string) ProviderLogin {
	t.Helper()
	code, body := providerLoginRaw(e, method, path)
	if code != http.StatusOK {
		t.Fatalf("%s %s = %d, want %d: %s", method, path, code, http.StatusOK, body)
	}
	return decode[ProviderLogin](t, body)
}

func TestProviderLoginTwoNodesStartAndSilentNode(t *testing.T) {
	alpha := newClusterNode(t, "alpha", "1")
	beta := newClusterNode(t, "beta", "2")
	pairNodes(t, alpha, beta)
	alpha.api.providerAskFor = 300 * time.Millisecond
	alpha.api.providerStartAskFor = 900 * time.Millisecond
	alpha.seats.LoginTick = 10 * time.Millisecond
	beta.seats.LoginTick = 10 * time.Millisecond
	script := providerScript(t, grokAddressLine+"\nsleep 1\n")
	beta.seats.FindLoginProgram = func(program string) (string, error) { return script, nil }

	// A start asked on alpha for beta's line runs on beta and returns beta's address.
	start := providerLoginCall(t, alpha.env, http.MethodPost, "/api/provider-logins/grok/home-1/start?node=beta")
	if start.State != "waiting" || start.URL != grokAddress {
		t.Fatalf("start on beta line = %+v, want waiting with %s", start, grokAddress)
	}
	if _, err := os.Stat(filepath.Join(beta.dataDir, "homes", "home-1", ".grok")); err != nil {
		t.Fatalf("the sign-in did not create beta's home folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(alpha.dataDir, "homes", "home-1", ".grok")); !os.IsNotExist(err) {
		t.Fatalf("the sign-in ran on alpha instead of beta: %v", err)
	}
	writeProviderFile(t, filepath.Join(beta.dataDir, "homes", "home-1", ".grok", "auth.json"),
		`{"acct":{"email":"beta@example.com"}}`)
	state := providerLoginCall(t, alpha.env, http.MethodGet, "/api/provider-logins/grok/home-1?node=beta")
	if state.State != "signed_in" || state.Email != "beta@example.com" {
		t.Fatalf("state on beta line = %+v, want signed_in as beta@example.com", state)
	}
	poll := providerLoginCall(t, alpha.env, http.MethodGet, "/api/provider-logins/grok/home-1/poll?node=beta")
	if poll.State != "signed_in" || poll.Email != "beta@example.com" {
		t.Fatalf("poll on beta line = %+v, want signed_in as beta@example.com", poll)
	}

	// A peer that never answers is reported as not answering after the short timeouts.
	silentDone := make(chan struct{})
	silent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-silentDone:
		}
	}))
	t.Cleanup(func() {
		close(silentDone)
		silent.Close()
	})
	moveMust(t, alpha.st.UpsertPeer(t.Context(), store.Peer{Name: "silent", BaseURL: silent.URL, Enabled: true, PairedAt: time.Now().Unix()}))
	moveMust(t, alpha.api.writePeerKey("silent", "silent-key"))

	answers := make(chan struct {
		code int
		body []byte
	}, 1)
	go func() {
		code, body := providerLoginRaw(alpha.env, http.MethodGet, "/api/provider-logins/grok/home-1?node=silent")
		answers <- struct {
			code int
			body []byte
		}{code, body}
	}()
	time.Sleep(20 * time.Millisecond)
	began := time.Now()
	local := providerLoginCall(t, alpha.env, http.MethodGet, "/api/provider-logins/grok/home-1")
	localTime := time.Since(began)
	if local.State != "none" {
		t.Fatalf("local state on alpha = %+v, want none", local)
	}
	if localTime >= alpha.api.providerAskFor/2 {
		t.Fatalf("a local state call took %v while a silent peer was asked, want less than %v", localTime, alpha.api.providerAskFor/2)
	}
	silentState := <-answers
	if silentState.code != http.StatusOK {
		t.Fatalf("state for the silent node = %d, want 200: %s", silentState.code, silentState.body)
	}
	if got := decode[ProviderLogin](t, silentState.body); got.State != "not_answering" {
		t.Fatalf("state for the silent node = %+v, want not_answering", got)
	}

	began = time.Now()
	poll = providerLoginCall(t, alpha.env, http.MethodGet, "/api/provider-logins/grok/home-1/poll?node=silent")
	pollTime := time.Since(began)
	if poll.State != "not_answering" {
		t.Fatalf("poll for the silent node = %+v, want not_answering", poll)
	}
	if pollTime >= 2*alpha.api.providerAskFor {
		t.Fatalf("poll for the silent node took %v, want less than %v", pollTime, 2*alpha.api.providerAskFor)
	}

	began = time.Now()
	start = providerLoginCall(t, alpha.env, http.MethodPost, "/api/provider-logins/grok/home-1/start?node=silent")
	startTime := time.Since(began)
	if start.State != "not_answering" {
		t.Fatalf("start for the silent node = %+v, want not_answering", start)
	}
	if startTime < alpha.api.providerStartAskFor/2 || startTime >= 2*alpha.api.providerStartAskFor {
		t.Fatalf("start for the silent node took %v, want about %v", startTime, alpha.api.providerStartAskFor)
	}
}

func TestProviderLoginRejectsCallsWithoutPairing(t *testing.T) {
	alpha := newClusterNode(t, "alpha", "1")
	beta := newClusterNode(t, "beta", "2")
	pairNodes(t, alpha, beta)
	marker := filepath.Join(t.TempDir(), "started")
	script := providerScript(t, "touch "+fmt.Sprintf("%q", marker)+"\n"+grokAddressLine+"\nsleep 1\n")
	beta.seats.FindLoginProgram = func(program string) (string, error) { return script, nil }
	key, err := alpha.api.readPeerKey("beta")
	if err != nil {
		t.Fatal(err)
	}
	ask := providerLoginAsk{Program: "grok", Home: "home-1", Node: "beta"}

	for _, badKey := range []string{"", "not-a-key"} {
		for _, path := range []string{"/api/peer/provider-logins/state", "/api/peer/provider-logins/start"} {
			code, body := peerSeatRequest(t, beta.web, http.MethodPost, path, badKey, ask)
			if code != http.StatusUnauthorized {
				t.Fatalf("POST %s with key %q = %d, want 401: %s", path, badKey, code, body)
			}
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("an unpaired start ran the program: %v", err)
	}

	code, body := peerSeatRequest(t, beta.web, http.MethodPost, "/api/peer/provider-logins/state", key, ask)
	if code != http.StatusOK {
		t.Fatalf("paired state = %d, want 200: %s", code, body)
	}
	if got := decode[ProviderLogin](t, body); got.State != "none" {
		t.Fatalf("paired state = %+v, want none", got)
	}
	code, body = peerSeatRequest(t, beta.web, http.MethodPost, "/api/peer/provider-logins/start", key, ask)
	if code != http.StatusOK {
		t.Fatalf("paired start = %d, want 200: %s", code, body)
	}
	if got := decode[ProviderLogin](t, body); got.State != "waiting" || got.URL != grokAddress {
		t.Fatalf("paired start = %+v, want waiting with %s", got, grokAddress)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the paired start did not run the program: %v", err)
	}
}

func TestProviderLoginHomesViewListsNodes(t *testing.T) {
	alpha := newClusterNode(t, "alpha", "1")
	beta := newClusterNode(t, "beta", "2")
	pairNodes(t, alpha, beta)
	moveMust(t, alpha.st.UpsertPeer(t.Context(), store.Peer{Name: "gamma", BaseURL: "http://127.0.0.1:1", Enabled: false, PairedAt: time.Now().Unix()}))

	view := decode[HomesView](t, alpha.ok("GET", "/api/homes", nil, http.StatusOK))
	want := []string{"alpha", "beta"}
	if !slices.Equal(view.Nodes, want) {
		t.Fatalf("homes nodes = %v, want %v", view.Nodes, want)
	}
}
