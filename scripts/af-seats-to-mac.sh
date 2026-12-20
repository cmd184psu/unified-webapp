#!/usr/bin/env bash
# rockymac lets go of login-3 and login-4; the Mac starts its seats for them. See af-seat-shift.sh.
exec "$(dirname "$0")/af-seat-shift.sh" to-mac "$@"
