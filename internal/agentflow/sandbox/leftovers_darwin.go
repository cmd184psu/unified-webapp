package sandbox

import (
	"bytes"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// EndHome ends the programs whose HOME is the folder home or lies below it. A command can start a program in a process group of its
// own, which EndLeftovers does not reach. The home folder of a stage belongs to that stage alone, so nothing else has
// it. macOS does not tell the environment of its own programs, such as sleep: those are not found.
func EndHome(home string) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil || home == "" {
		return
	}
	mark := []byte("\x00HOME=" + home)
	for _, p := range procs {
		pid := int(p.Proc.P_pid)
		if args, err := unix.SysctlRaw("kern.procargs2", pid); err == nil && hasHome(args, mark) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

// hasHome says that mark stands among the arguments and variables of a program, with nothing or a folder after it.
func hasHome(args, mark []byte) bool {
	_, after, found := bytes.Cut(args, mark)
	return found && len(after) > 0 && (after[0] == 0 || after[0] == '/')
}
