#!/bin/sh
# A fake owner-run queue seat: on "check your queue" it reads QUEUE_FILE, finds the RESULT.json
# path agentflow wrote there and acts as QSEAT_MODE says. react: report done. question: ask,
# read the answer, report. deaf: ignore every nudge (prints nothing). halt: show a takeover
# prompt and never react. refused: the first nudge gets "session ended before this request" and the seat waits to be told "continue", then carries on. ended: the first nudge ends its session ("free session ended"); it then ignores everything until "/new", and reacts after that. Empty lines (the nudge's second Enter) are ignored.
if [ "$QSEAT_MODE" = halt ]; then
  echo "Your paid session is in use elsewhere. Take over to move it here"
fi
echo "owner seat idle"
dead=0; died=0
while read -r line; do
  if [ "$QSEAT_MODE" = released ]; then
    # released: the first nudge ends the session with a retry prompt; one Enter (an empty line) restarts it.
    if [ -z "$line" ]; then [ "$dead" = 1 ] && { dead=0; echo "owner seat idle"; }; continue; fi
    case "$line" in
    "check your queue"*|"please take a look at your queue"*|"please check your queue for work"*)
      if [ "$died" = 0 ]; then died=1; dead=1; echo "This session was released. Enter: retry"; continue; fi
      [ "$dead" = 1 ] && continue ;;
    *) continue ;;
    esac
  fi
  [ -z "$line" ] && continue
  if [ "$QSEAT_MODE" = refused ]; then
    # refused: the first nudge gets an error but the session lives on; it ignores everything until it is
    # told to continue, then carries on with the job it already has (no /new, no new nudge needed).
    case "$line" in
    "check your queue"*|"please take a look at your queue"*|"please check your queue for work"*)
      if [ "$died" = 0 ]; then died=1; dead=1; echo "Error"; echo "Your session ended before this request started. Send your message again to start a new one."; continue; fi ;;
    continue) if [ "$dead" = 1 ]; then dead=0; line="check your queue"; else continue; fi ;;
    *) continue ;;
    esac
  fi
  if [ "$QSEAT_MODE" = ended ]; then
    case "$line" in
    "/new") if [ "$dead" = 1 ]; then dead=0; echo "owner seat idle"; fi; continue ;;
    "check your queue"*|"please take a look at your queue"*|"please check your queue for work"*)
      if [ "$died" = 0 ]; then died=1; dead=1; echo "Error: Your free session ended, so the agent stopped here. Send a message to start a new session and continue."; continue; fi
      [ "$dead" = 1 ] && continue ;;
    *) continue ;;
    esac
  fi
  case "$QSEAT_MODE" in deaf|halt) continue ;; esac
  case "$QSEAT_MODE" in
  working)
    case "$line" in "check your queue"*|"please take a look at your queue"*|"please check your queue for work"*) echo "agent working..." ;; esac
    continue
    ;;
  esac
  case "$line" in
  "check your queue"*|"please take a look at your queue"*|"please check your queue for work"*)
    echo "reading the queue"
    result=$(sed -n 's/.*write the file `\(.*RESULT\.json\)`.*/\1/p' "$QUEUE_FILE" | head -1)
    if [ "$QSEAT_MODE" = question ]; then
      printf '{"status":"question","question":"tabs or spaces?"}' > "$result"
      answer=""; while [ -z "$answer" ]; do read -r answer; done
      echo "answer: $answer"
      printf '{"status":"done","summary":"used %s"}' "$answer" > "$result"
    else
      printf '{"status":"done","summary":"queue task done","files_changed":["a.go"]}' > "$result"
    fi
    ;;
  *) echo "got: $line" ;;
  esac
done
