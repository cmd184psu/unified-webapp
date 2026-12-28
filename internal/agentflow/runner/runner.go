// Package runner defines the runner-agnostic AgentRunner interface through
// which every agentflow model call goes (AR1, MB1). Nothing here knows about a
// concrete agent program; adapters live in subpackages.
package runner

import (
	"cmp"
	"context"
	"fmt"
	"time"
)

// ErrClass classifies why a run failed. The engine maps these to infra versus
// attempt failures; the adapter decides which class a raw failure belongs to.
type ErrClass string

const (
	ErrCredentialRejected ErrClass = "credential_rejected"
	ErrNone               ErrClass = ""
	ErrRateLimit          ErrClass = "rate_limit"
	// ErrUsageTapped: the provider says this key or account is used up until a time (a daily or
	// per-key limit, a quota, out of credits). Not a rate limit (retry soon) and not a strike.
	ErrUsageTapped ErrClass = "usage_tapped"
	ErrUnreachable ErrClass = "unreachable"
	ErrCrash       ErrClass = "crash"
	ErrTimeout     ErrClass = "timeout"
	// ErrContext: the model ran out of context window mid-task (finish reason
	// "length"). The host's setting is at fault, not the model.
	ErrContext ErrClass = "context_full"
	// ErrSeatBusy: a seat turned the stage away because it is working or resting. Nobody is
	// at fault; the stage is re-picked later in the same attempt.
	ErrSeatBusy ErrClass = "seat_busy"
	// ErrSeatInUse: the seat's screen shows it is in use elsewhere; the stage is
	// re-picked like ErrSeatBusy.
	ErrSeatInUse ErrClass = "seat_in_use"
	// ErrDetached: the call stopped waiting but the work goes on outside this
	// process (a seat in a terminal session that outlives a restart). The engine
	// writes no outcome; the stage is adopted again when the process is back.
	ErrDetached ErrClass = "detached"
)

// Valid reports whether c is one of the defined classes.
func (c ErrClass) Valid() bool {
	switch c {
	case ErrCredentialRejected, ErrNone, ErrRateLimit, ErrUsageTapped, ErrUnreachable, ErrCrash, ErrTimeout, ErrContext, ErrSeatBusy, ErrSeatInUse, ErrDetached:
		return true
	}
	return false
}

// Backend is a model host in agentflow terms (AR3). Adapters translate it into
// whatever their agent program needs.
type Backend struct {
	Name    string
	Host    string
	APIType string
	// CLIPath overrides the program an adapter with swappable binaries runs;
	// empty keeps its global path. It is per backend so two such CLIs can share
	// one adapter without one binary replacing the other.
	CLIPath string
	// Slots is how many stages the backend runs at once; for a seat it is how many
	// open tasks the seat may hold.
	Slots int
}

// Request is one model call.
type Request struct {
	Role string
	// Answer names the form of the answer when it is not the role's own, such as "judge". The prompt describes it.
	Answer  string
	Backend Backend
	Model   string
	// Family is the model family the job was given to. A terminal seat can run several models and is put
	// on this one before it gets the job; empty leaves the seat as it is.
	Family string
	// SeatModel is the target model name selected for a terminal seat stage.
	SeatModel string
	// KeepSession is true when the seat must keep its open session without /new or /model.
	KeepSession bool
	// FallbackAllowed is true when all three primary allowed models are recorded used up for the seat's home.
	FallbackAllowed bool
	// UsedUpModels lists the models recorded used up for the seat's home.
	UsedUpModels []string
	// Workdir is the directory the agent works in (the task worktree).
	Workdir string
	// Damaged, set for a stage that may only read, lists the files changed or deleted since it
	// started. A runner that cannot confine its agent polls it and stops the agent.
	Damaged func(context.Context) []string
	// StageDir is the per-stage directory holding prompt.md, the frozen runner
	// config and the agent's private home.
	StageDir string
	// PromptPath is the prompt file the engine wrote before the call. The prompt
	// can exceed 500 KB, so it is a file and never an argument or a field.
	PromptPath string
	// Message is a short instruction accompanying the prompt. Adapters that pipe
	// the prompt on stdin ignore it.
	Message string
	// SessionID, when set, continues an earlier session of the same adapter for
	// the corrective follow-up (SO2); PromptPath then holds the new prompt.
	SessionID string
	// Plugins are the project's pinned, opted-in runner plugins (OA3); empty
	// for a project that has opted into none, which is the default.
	Plugins []Plugin
	Env     []string
	// Barred are folders the project lets no job read (T29). A runner that confines its program hides them.
	Barred []string
	// Read are the folders outside the project that its jobs may read. A runner that confines its program opens them.
	Read []string
	// Job names the engine job this call serves, for runners that route work through a
	// message service; zero for calls that belong to no stage (a model check).
	Job Job
	// Budget is the role's time budget for runners that keep their own clock (seats):
	// the engine then sets no deadline on the call, and a seat silent past the budget
	// is reported as needing attention instead of failing. Zero means no budget.
	Budget time.Duration
	// CommandLimit is the longest one of the agent's commands may take, where the runner runs them itself. Zero is the
	// runner's own limit. CommandHint tells the agent what to do when a command was stopped for it.
	CommandLimit time.Duration
	CommandHint  string
	// OnEvent, when set, receives events as they arrive so the engine can stream
	// them to the job log. Result.Events still holds the full list.
	OnEvent func(Event)
}

// AnswerForm is the name of the form that the answer takes.
func (r Request) AnswerForm() string { return cmp.Or(r.Answer, r.Role) }

// Job identifies the stage a model call belongs to.
type Job struct {
	// Project is the project slug, empty for calls outside a project.
	Project string
	Effort  int64
	Stage   int64
	Task    string // the task's key, empty for the planning roles
	Attempt int64
}

// Event is one runner-neutral entry of the event stream.
type Event struct {
	Type string
	Text string
	Raw  []byte
}

// Usage is token accounting for a run.
type Usage struct {
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
}

// TrackedCommand is one command the seat runs that AF watches for memory use.
// It lives here so an adapter can build one without importing the engine, which
// would close the engine test import cycle; the engine holds this shape too.
type TrackedCommand struct {
	PID     int                     `json:"pid"`
	Kind    string                  `json:"kind"`
	Project string                  `json:"project"`
	Task    string                  `json:"task"`
	Role    string                  `json:"role"`
	Command string                  `json:"command"`
	Build   string                  `json:"build"`
	Started time.Time               `json:"started"`
	Place   any                     `json:"-"`
	Cancel  context.CancelCauseFunc `json:"-"`
}

// Result is the outcome of a call. When Run returns a non-nil error, Final and
// Events may still hold partial output. Result.ErrClass mirrors the class of
// the returned *Error, which is the source of truth.
//
// Timeouts: the engine derives the role timeout in its own context and checks
// the parent context separately. Parent cancel is infra; a role deadline is a
// timeout (attempt failure).
type Result struct {
	Final  string
	Events []Event
	Usage  *Usage
	// SessionID identifies the session for a later corrective follow-up.
	SessionID string
	// Incomplete is true when the run ended without a final answer although
	// nothing failed (for example a rejected permission prompt).
	Incomplete bool
	ErrClass   ErrClass
}

// Runner executes model calls.
type Runner interface {
	Run(ctx context.Context, req Request) (Result, error)
	// Version reports the underlying agent program's version.
	Version(ctx context.Context) (string, error)
}

// Error is the error a Runner returns for a classified failure.
type Error struct {
	Class ErrClass
	Msg   string
	Cause error
	// Tokens is the context size at which an ErrContext run was cut off: the
	// window the host served the model with.
	Tokens int64
}

// Unwrap returns the underlying cause, if any.
func (e *Error) Unwrap() error { return e.Cause }

func (e *Error) Error() string {
	if e.Class == ErrCredentialRejected {
		return "backend credential rejected"
	}
	if e.Msg == "" {
		return fmt.Sprintf("runner: %s", e.Class)
	}
	return fmt.Sprintf("runner: %s: %s", e.Class, e.Msg)
}
