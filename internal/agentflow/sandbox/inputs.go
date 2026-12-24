package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

var inputEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// UnreadableInputExit is emitted by the sandbox probe with the unavailable
// variable name as its only output.
const UnreadableInputExit = 78

// Probe regular files by opening them, and directories by entering and listing
// them. Sandbox policies can allow metadata reads while denying content reads.
const feedbackInputProbe = `
check_input() {
	case "$1" in
		""|/*) ;;
		*) set -- "./$1" "$2" ;;
	esac
	if [ -f "$1" ]; then
		( : < "$1" ) 2>/dev/null && return
	elif [ -d "$1" ]; then
		( cd "$1" && /bin/ls -a . >/dev/null ) 2>/dev/null && return
	fi
	printf '%s\n' "$2"
	exit 78
}
`

// ReadableInputsCommand runs the built-in filesystem probe under the same
// policy as a normal sandbox command. The probe's script is internal and
// references only validated variable names. Values enter via Spec.Env.
func ReadableInputsCommand(ctx context.Context, spec Spec, names []string) (*exec.Cmd, error) {
	argv, err := readableInputsArgv(names)
	if err != nil {
		return nil, err
	}
	spec.Argv = argv
	return Command(ctx, spec)
}

func readableInputsArgv(names []string) ([]string, error) {
	var script strings.Builder
	script.WriteString(feedbackInputProbe)
	for _, name := range names {
		if !inputEnvName.MatchString(name) {
			return nil, errors.New("sandbox: required input variable has an invalid name")
		}
		fmt.Fprintf(&script, "check_input \"${%s-}\" %s\n", name, name)
	}
	return []string{"/bin/sh", "-c", script.String()}, nil
}
