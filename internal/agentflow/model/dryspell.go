package model

// DrySpell is the engine-only meta state that the review loop reads when it
// would otherwise fail for lack of an independent reviewer. It is persisted
// on model.Review for the dry-spell hold/continue behavior and is read by
// review.go and the store scan path.
type DrySpell struct {
	State        string `json:"state"`
	Family       string `json:"family"`
	WaitStarted  int64  `json:"wait_started"`
	ResumeReason string `json:"resume_reason"`
}
