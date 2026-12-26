package api

import (
	"context"
	"time"
)

// ProviderLogin is where a Grok or Codex sign-in of a home stands: "waiting" (the address to open is in URL),
// "signed_in" (Email says as whom), "failed" (Reason says why) or "none".
type ProviderLogin struct {
	State  string `json:"state"`
	URL    string `json:"url,omitempty"`
	Code   string `json:"code,omitempty"`
	Email  string `json:"email,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// providerSignIn is one sign-in program running for a program and a home.
type providerSignIn struct {
	program, home, state, url, code string // state is "starting" or "waiting"
	startedAt                       time.Time
	cancel                          context.CancelFunc
	done                            chan struct{} // closed when the program has stopped
	exited                          bool
	exitErr                         error
}

// providerProgram says how a provider's sign-in program runs and what its auth file looks like.
type providerProgram struct {
	name, dir, env, host string
	argv                 []string
	showsCode            bool
}

const (
	providerLoginOutputCap  = 64 << 10
	providerLoginStartWait  = 15 * time.Second
	providerLoginLife       = 15 * time.Minute
	providerLoginTick       = 500 * time.Millisecond
	providerReasonNoProgram = "program not found"
	providerReasonNoAddress = "no address printed"
	providerReasonExited    = "program exited with an error"
	providerReasonRanOut    = "ran out after 15 minutes"
)

var providerHomes = []string{"home-1", "home-2", "home-3", "home-4"}

// providerProgramTable says how a provider's sign-in runs. Only grok and codex have one.
func providerProgramTable(program string) (providerProgram, bool) {
	return providerProgram{}, false
}

// ProviderLoginState reports whether the home is signed in for the program and as whom.
func (m *SeatManager) ProviderLoginState(ctx context.Context, program, home string) (ProviderLogin, error) {
	return ProviderLogin{}, nil
}

// ProviderLoginStart starts a sign-in for the program and home and returns the address it prints.
func (m *SeatManager) ProviderLoginStart(ctx context.Context, program, home string) (ProviderLogin, error) {
	return ProviderLogin{}, nil
}

// ProviderLoginPoll reports how the sign-in for the program and home stands.
func (m *SeatManager) ProviderLoginPoll(ctx context.Context, program, home string) (ProviderLogin, error) {
	return ProviderLogin{}, nil
}
