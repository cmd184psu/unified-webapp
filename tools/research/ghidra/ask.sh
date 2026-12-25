#!/bin/sh
# Asks Ghidra a question about a program. Everything Ghidra writes goes to a scratch folder.
#
#   ask.sh PROGRAM functions [WORD...]    the functions whose name holds every word
#   ask.sh PROGRAM strings [WORD...]      the texts that hold every word, and where they are used
#   ask.sh PROGRAM show ADDRESS...        the code around each address, then its whole function (or the data there)
#   ask.sh PROGRAM callers ADDRESS...     who calls the function at each address
#
# The first question about a program analyses it, which can take minutes for a large one. Later questions with
# the same TMPDIR use that analysis. To use an analysis that exists already, set GHIDRA_PROJECT to its folder and
# name (such as /data/proj/game); it is copied, never changed. LINES_AROUND is how many lines before and after an
# address are shown first (15).
set -eu
[ $# -ge 2 ] || { sed -n '2,/^set/p' "$0" | sed '$d;s/^# \{0,1\}//' >&2; exit 2; }
program=$1
shift
[ -f "$program" ] || { echo "there is no program $program" >&2; exit 2; }
here=$(cd "$(dirname "$0")" && pwd)

ghidra=${GHIDRA_HOME:-}
if [ -z "$ghidra" ]; then
	for candidate in /opt/homebrew/opt/ghidra/libexec /usr/local/opt/ghidra/libexec /opt/ghidra /usr/share/ghidra; do
		[ -x "$candidate/support/analyzeHeadless" ] && ghidra=$candidate && break
	done
fi
[ -n "$ghidra" ] || { echo "Ghidra was not found; set GHIDRA_HOME" >&2; exit 2; }
if [ -z "${JAVA_HOME:-}" ]; then
	for candidate in /opt/homebrew/opt/openjdk@25 /opt/homebrew/opt/openjdk@21 /opt/homebrew/opt/openjdk; do
		[ -x "$candidate/bin/java" ] && JAVA_HOME=$candidate && export JAVA_HOME && break
	done
fi

scratch=${TMPDIR:-/tmp}/ask-ghidra
mkdir -p "$scratch/home" "$scratch/tmp" "$scratch/projects"
name=$(basename "$program")
key=$(printf '%s' "$program" | cksum | cut -d' ' -f1)-$(wc -c < "$program" | tr -d ' ')
project=$scratch/projects/$key
answer=$scratch/answer.$$
log=$scratch/log.$$
trap 'rm -f "$answer"' EXIT
export JAVA_TOOL_OPTIONS="-Duser.home=$scratch/home -Djava.io.tmpdir=$scratch/tmp"

if [ ! -f "$project/ready" ]; then
	mkdir -p "$project"
	if [ -n "${GHIDRA_PROJECT:-}" ]; then
		cp -R "$GHIDRA_PROJECT.gpr" "$project/program.gpr"
		cp -R "$GHIDRA_PROJECT.rep" "$project/program.rep"
	else
		"$ghidra/support/analyzeHeadless" "$project" program -import "$program" -overwrite > "$log" 2>&1 ||
			{ tail -5 "$log" >&2; exit 1; }
	fi
	touch "$project/ready"
fi
"$ghidra/support/analyzeHeadless" "$project" program -process "$name" -noanalysis -readOnly \
	-scriptPath "$here" -postScript AskProgram.java "$answer" "$@" > "$log" 2>&1 || true
[ -f "$answer" ] || { grep -E 'ERROR|Exception' "$log" | head -5 >&2; exit 1; }
cat "$answer"
