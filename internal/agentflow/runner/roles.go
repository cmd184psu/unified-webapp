package runner

// WritesWorktree reports whether a stage role edits the task worktree: the
// worker, the optional cleanup pass, and the merger, which resolves conflict
// markers in it. Every other role only reads. All runners decide their
// sandbox and permission mode with this one definition; each used to keep its
// own copy, and a role added to one was missed by the others.
func WritesWorktree(role string) bool {
	return role == "worker" || role == "cleanup" || role == "merger"
}
