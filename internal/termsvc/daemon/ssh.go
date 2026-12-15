package daemon

// SSHArgv returns an argv for running a session through the local ssh client.
// The returned environment is nil so a session launched with it does not
// inherit the caller's environment; Spec.Env must be supplied separately when
// the caller wants one.
func SSHArgv(args ...string) ([]string, []string) {
	return append([]string{"ssh"}, args...), nil
}
