#!/bin/sh
# A fake owner-run queue seat: on a nudge it reads the task file the nudge names, finds the RESULT.json
# path agentflow wrote there and acts as QSEAT_MODE says. react: report done. question: ask,
# read the answer, report. deaf: ignore every nudge (prints nothing). halt: show a takeover
# prompt and never react. refused: the first nudge gets "session ended before this request" and the seat waits to be told "continue", then carries on. ended: the first nudge ends its session ("free session ended"); it goes on when it is asked to in the same chat; after "/new" it knows nothing of the task. Empty lines (the nudge's second Enter) are ignored.
# released: the first nudge ends the session with a retry prompt; one Enter (an empty line) restarts it.
#   By default that Enter brings the seat back to idle and the task must be given again.
# released-resend: as released, but the Enter makes the seat resend the message it already has, so it
#   starts working on its own.
resend=0
[ "$QSEAT_MODE" = released-resend ] && resend=1
if [ "$QSEAT_MODE" = halt ]; then
  echo "Your paid session is in use elsewhere. Take over to move it here"
fi
# blank: told "blankscreen" it empties the screen, then ignores everything, as a terminal that stopped drawing.
echo "owner seat idle"
dead=0; died=0
task=""
case "$QSEAT_MODE" in takes*) echo "owner seat idle" ;; esac
while read -r line; do
  named=$(printf '%s\n' "$line" | sed -n 's/^[^/]*\(\/[^ ]*TASK-[^ ]*\.md\).*/\1/p'); [ -n "$named" ] && task=$named
  if [ "$QSEAT_MODE" = released ] || [ "$resend" = 1 ]; then
    # released: the first nudge ends the session with a retry prompt; one Enter (an empty line) restarts it.
    if [ -z "$line" ]; then
      if [ "$dead" = 1 ]; then
        dead=0
        if [ "$resend" = 1 ]; then
          echo "agent working... working... working"
          result=$(sed -n 's/.*write the file `\(.*RESULT\.json\)`.*/\1/p' "$task" | head -1)
          word=$(sed -n 's/.*Check word: `\([^`]*\)`.*/\1/p' "$task" | head -1)
          printf '{"status":"done","summary":"queue task done","files_changed":["a.go"],"end_marker":"%s"}' "$word" > "$result"
        else
          echo "owner seat idle"
        fi
      fi
      continue
    fi
    case "$line" in
    "do this task:"*|"can you do this task?"*|"please take a look at"*|"could you work through"*|"have a go at"*|"check your queue"*)
      if [ "$died" = 0 ]; then died=1; dead=1; echo "This session was released. Enter: retry"; continue; fi
      [ "$dead" = 1 ] && continue ;;
    *) continue ;;
    esac
  fi
  [ -z "$line" ] && continue
  if [ "$QSEAT_MODE" = blank ]; then [ "$line" = blankscreen ] && printf '\f'; continue; fi
  if [ "$QSEAT_MODE" = refused ]; then
    # refused: the first nudge gets an error but the session lives on; it ignores everything until it is
    # told to continue, then carries on with the job it already has (no /new, no new nudge needed).
    case "$line" in
    "do this task:"*|"can you do this task?"*|"please take a look at"*|"could you work through"*|"have a go at"*|"check your queue"*)
      if [ "$died" = 0 ]; then died=1; dead=1; echo "Error"; echo "Your session ended before this request started. Send your message again to start a new one."; continue; fi ;;
    continue) if [ "$dead" = 1 ]; then dead=0; line="do this task: again"; else continue; fi ;;
    *) continue ;;
    esac
  fi
  if [ "$QSEAT_MODE" = ended ]; then
    case "$line" in
    "/new") [ "$dead" = 1 ] && task=""; continue ;;
    "please go on where you stopped:"*) if [ "$dead" = 1 ] && [ -n "$task" ]; then dead=0; line="do this task: again"; else continue; fi ;;
    "do this task:"*|"can you do this task?"*|"please take a look at"*|"could you work through"*|"have a go at"*|"check your queue"*)
      if [ "$died" = 0 ]; then died=1; dead=1; echo "Error: Your free session ended, so the agent stopped here. Send a message to start a new session and continue."; continue; fi
      [ "$dead" = 1 ] && continue ;;
    *) continue ;;
    esac
  fi
  if [ "$QSEAT_MODE" = asks ]; then
    # asks: it reads the task, asks whether to do it, and does it when it is told to go on.
    case "$line" in
    "Yes, go on"*) line="do this task: again" ;;
    "/new") continue ;;
    *) echo "You only asked me to look. Tell me if you want me to run the task."; echo "owner seat idle"; continue ;;
    esac
  fi
  case "$QSEAT_MODE" in deaf|halt) continue ;; esac
  case "$QSEAT_MODE" in
  badresult)
    # badresult: go on working, and answer the task and its correction with an unreadable report.
    case "$line" in
    "do this task:"*|"can you do this task?"*|"please take a look at"*|"could you work through"*|"have a go at"*|"check your queue"*) result=$(sed -n 's/.*write the file `\(.*RESULT\.json\)`.*/\1/p' "$task" | head -1) ;;
    "agentflow "*) ;;
    *) continue ;;
    esac
    echo "agent working..."; echo "not json" > "$result"
    continue
    ;;
  takes|takes-busy)
    # takes: react to the nudge, then sit idle without ever writing a result. takes-busy: go on working.
    after="owner seat idle"; [ "$QSEAT_MODE" = takes-busy ] && after="agent working..."
    case "$line" in "do this task:"*|"can you do this task?"*|"please take a look at"*|"could you work through"*|"have a go at"*|"check your queue"*) echo "reading the queue"; echo "$after" ;; esac
    continue
    ;;
  working)
    case "$line" in "do this task:"*|"can you do this task?"*|"please take a look at"*|"could you work through"*|"have a go at"*|"check your queue"*) echo "agent working..." ;; esac
    continue
    ;;
  esac
  # two-steps: the answer is written first and the check word is added a moment later, in the same turn.
  # forgets: the turn ends without the check word; the seat adds it when it is asked for it.
  case "$QSEAT_MODE" in two-steps|forgets)
    case "$line" in
    *end_marker*)
      [ -e "$result" ] && printf '{"status":"done","summary":"queue task done","files_changed":["a.go"],"end_marker":"%s"}' "$word" > "$result" ;;
    *TASK-*)
      result=$(sed -n 's/.*write the file `\(.*RESULT\.json\)`.*/\1/p' "$task" | head -1)
      word=$(sed -n 's/.*Check word: `\([^`]*\)`.*/\1/p' "$task" | head -1)
      echo "agent working..."
      printf '{"status":"done","summary":"queue task done","files_changed":["a.go"]}' > "$result"
      if [ "$QSEAT_MODE" = two-steps ]; then
        sleep 1
        [ -e "$result" ] && printf '{"status":"done","summary":"queue task done","files_changed":["a.go"],"end_marker":"%s"}' "$word" > "$result"
      fi
      printf '\f'; echo "owner seat idle" ;;
    esac
    continue ;;
  esac
  # astray: it reports done with its file in another folder, and puts it right when it is asked.
  case "$QSEAT_MODE,$line" in "astray,agentflow sees no changed file"*)
    printf x > "$QUEUE_FILE.moved"
    printf '{"status":"done","summary":"put in the right folder","files_changed":["a.go"],"end_marker":"%s"}' "$word" > "$result"
    continue ;;
  esac
  case "$line" in
  "do this task:"*|"can you do this task?"*|"please take a look at"*|"could you work through"*|"have a go at"*|"check your queue"*)
    echo "reading the queue"
    # A real seat shows its working sign from the start, so it stands there before the result does.
    case "$QSEAT_MODE" in wrapping|checks) echo "agent working..." ;; esac
    result=$(sed -n 's/.*write the file `\(.*RESULT\.json\)`.*/\1/p' "$task" | head -1)
    word=$(sed -n 's/.*Check word: `\([^`]*\)`.*/\1/p' "$task" | head -1)
    if [ "$QSEAT_MODE" = question ]; then
      printf '{"status":"question","question":"tabs or spaces?"}' > "$result"
      answer=""; while [ -z "$answer" ]; do read -r answer; done
      echo "answer: $answer"
      printf '{"status":"done","summary":"used %s","end_marker":"%s"}' "$answer" "$word" > "$result"
    elif [ "$QSEAT_MODE" = judges ]; then
      printf '{"status":"done","end_marker":"%s","output":{"decision":"rewrite","reason":"the test may change"}}' "$word" > "$result"
    else
      printf '{"status":"done","summary":"queue task done","files_changed":["a.go"],"end_marker":"%s"}' "$word" > "$result"
    fi
    if [ "$QSEAT_MODE" = wrapping ]; then
      # The result is written but the turn is not over: the working sign stays up for a moment.
      sleep 1; printf '\f'; echo "owner seat idle"
    fi
    if [ "$QSEAT_MODE" = checks ]; then
      # The seat reads its result once more in the same turn, and corrects it.
      sleep 1
      if [ -e "$result" ]; then printf '{"status":"done","summary":"looked over once more","files_changed":["a.go"],"end_marker":"%s"}' "$word" > "$result"
      else touch "$result.searched-for"; fi
      printf '\f'; echo "owner seat idle"
    fi
    ;;
  *) echo "got: $line" ;;
  esac
done
