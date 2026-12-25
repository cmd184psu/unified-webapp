package sandbox

import (
	"bytes"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// EndHome ends the programs whose HOME is the folder home. A command can start a program in a process group of its
// own, which EndLeftovers does not reach. The home folder of a stage belongs to that stage alone, so nothing else has
// it. macOS does not tell the environment of its own programs, such as sleep: those are not found.
func EndHome(home string) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil || home == "" {
		return
	}
	mark := []byte("\x00HOME=" + home + "\x00")
	for _, p := range procs {
		pid := int(p.Proc.P_pid)
		if args, err := unix.SysctlRaw("kern.procargs2", pid); err == nil && bytes.Contains(args, mark) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}
