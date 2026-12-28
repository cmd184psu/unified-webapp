package verify

import "fmt"

// NoCommandError is a check that never ran: its program, or one that it calls, is not there or may not be run. It says
// nothing about the work by itself.
type NoCommandError struct {
	Argv   Argv
	Exit   int
	Output string
}

func (e *NoCommandError) Error() string {
	return fmt.Sprintf("command could not start (exit %d): %s", e.Exit, e.Output)
}
