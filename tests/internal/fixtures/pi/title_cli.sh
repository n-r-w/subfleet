#!/bin/sh
# Deterministic Pi CLI for title and next-prompt generation scenarios.
set -eu
if [ "$1" = --version ]; then
  printf '1.10.0\n'
  exit 0
fi
[ "$1" = --print ] || exit 2
shift
if [ "$1" = --no-session ]; then shift; fi
[ "$1" = --mode ] && [ "$2" = json ] || exit 2
# Fixture replies are JSON-escaped text blocks in Pi's terminal assistant event.
reply() {
  printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"draft","textSignature":"{\\"phase\\":\\"commentary\\"}"},{"type":"text","text":"%s","textSignature":"{\\"phase\\":\\"final_answer\\"}"}]}}\n' "$1"
}
dir="${TITLE_FIXTURE_DIR:?}"
system=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --system-prompt) system="$2"; shift ;;
  esac
  shift
done
prompt="$(/bin/cat)"
printf 'call\n' >> "$dir/title-cli-calls.log"
mode="ok"
if [ -f "$dir/title-cli-mode" ]; then
  mode="$(/bin/cat "$dir/title-cli-mode")"
fi
emit_ok() {
  case "$system" in
    *'Suggest a database follow-up'*)
      # Require both the user's second line and the managed peer's reply.
      case "$prompt" in
        *'Trace WAL checkpoints'*'done'*) reply 'Check the checkpoint duration.' ;;
        *) exit 4 ;;
      esac
      ;;
    *'Project alpha instructions'*)
      reply 'Title: \"Alpha project fix\"'
      ;;
    *'Global custom instructions'*)
      reply 'Global custom title'
      ;;
    *)
      case "$prompt" in
        *'SQLite lock timeout'*)
          reply '```\nTitle: **Fix SQLite lock timeout**\n```'
          ;;
        *)
          reply 'Generated summary title'
          ;;
      esac
      ;;
  esac
}

wait_gate() {
  gate_name="$1"
  printf 'started\n' > "$dir/title-cli-started-$gate_name"
  while [ ! -f "$dir/title-cli-release-$gate_name" ]; do
    sleep 0.02
  done
}

case "$mode" in
  fail)
    printf 'upstream 503 overloaded\n' >&2
    exit 1
    ;;
  gate-ok:*)
    wait_gate "${mode#gate-ok:}"
    emit_ok
    ;;
  gate:*)
    wait_gate "${mode#gate:}"
    reply 'Late raced title'
    ;;
  ok)
    emit_ok
    ;;
  *)
    exit 3
    ;;
esac
