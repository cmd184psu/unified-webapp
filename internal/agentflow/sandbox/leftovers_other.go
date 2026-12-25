//go:build !darwin

package sandbox

// EndHome does nothing here: a command's programs live in a process space of their own, which ends with the command.
func EndHome(string) {}
