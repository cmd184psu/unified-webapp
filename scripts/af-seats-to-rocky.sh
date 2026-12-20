#!/usr/bin/env bash
# The Mac lets go of login-3 and login-4; rockymac takes them. See af-seat-shift.sh.
exec "$(dirname "$0")/af-seat-shift.sh" to-rocky "$@"
