package proto

import "errors"

// ProtocolVersion is the termsvc wire protocol version this build speaks.
const ProtocolVersion = 1

// Spec describes one terminal session to create.
type Spec struct {
	Name string            `json:"name"`
	Dir  string            `json:"dir,omitempty"`
	Argv []string          `json:"argv,omitempty"`
	Env  []string          `json:"env,omitempty"`
	Tags map[string]string `json:"tags,omitempty"`
	Home string            `json:"home,omitempty"`
	Cols int               `json:"cols,omitempty"`
	Rows int               `json:"rows,omitempty"`
}

// SessionInfo describes one session in a list reply.
type SessionInfo struct {
	Command []string `json:"command"`
	Dead    bool     `json:"dead"`
	Cols    int      `json:"cols"`
	Rows    int      `json:"rows"`
	Started int64    `json:"started"`
}

// Create
type CreateRequest struct {
	Version int  `json:"version,omitempty"`
	Spec    Spec `json:"spec"`
}

type CreateReply struct{}

// List
type ListRequest struct {
	Version int    `json:"version,omitempty"`
	Prefix  string `json:"prefix,omitempty"`
}

type ListReply struct {
	Sessions []string `json:"sessions,omitempty"`
}

// Has
type HasRequest struct {
	Version int    `json:"version,omitempty"`
	Name    string `json:"name"`
}

type HasReply struct {
	Has bool `json:"has"`
}

// Dead
type DeadRequest struct {
	Version int    `json:"version,omitempty"`
	Name    string `json:"name"`
}

type DeadReply struct {
	Dead bool `json:"dead"`
}

// Tag
type TagRequest struct {
	Version int    `json:"version,omitempty"`
	Name    string `json:"name"`
	Key     string `json:"key"`
}

type TagReply struct {
	Value string `json:"value"`
}

// Kill
type KillRequest struct {
	Version int    `json:"version,omitempty"`
	Name    string `json:"name"`
}

type KillReply struct{}

// SendText
type SendTextRequest struct {
	Version int    `json:"version,omitempty"`
	Name    string `json:"name"`
	Text    string `json:"text"`
}

type SendTextReply struct{}

// SendKeys
type SendKeysRequest struct {
	Version int      `json:"version,omitempty"`
	Name    string   `json:"name"`
	Keys    []string `json:"keys,omitempty"`
}

type SendKeysReply struct{}

// Capture
type CaptureRequest struct {
	Version int    `json:"version,omitempty"`
	Name    string `json:"name"`
	History int    `json:"history,omitempty"`
}

type CaptureReply struct {
	Screen string `json:"screen"`
}

// Resize
type ResizeRequest struct {
	Version int    `json:"version,omitempty"`
	Name    string `json:"name"`
	Cols    int    `json:"cols"`
	Rows    int    `json:"rows"`
}

type ResizeReply struct{}

// Attach
type AttachRequest struct {
	Version int    `json:"version,omitempty"`
	Name    string `json:"name"`
	Cols    int    `json:"cols,omitempty"`
	Rows    int    `json:"rows,omitempty"`
	History int    `json:"history,omitempty"`
}

type AttachReply struct{}

// AttachHeader is the one-line JSON header sent at the start of an attach stream.
type AttachHeader struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	Cols    int    `json:"cols,omitempty"`
	Rows    int    `json:"rows,omitempty"`
	History int    `json:"history,omitempty"`
}

// URLs
type URLsRequest struct {
	Version int    `json:"version,omitempty"`
	Name    string `json:"name"`
	History int    `json:"history,omitempty"`
}

type URLsReply struct {
	URLs []string `json:"urls,omitempty"`
}

// Error sentinels.
var (
	ErrNoSession       = errors.New("termsvc: no such session")
	ErrInvalidName     = errors.New("termsvc: invalid session name")
	ErrProtocolVersion = errors.New("termsvc: protocol version mismatch")
)
