#!/bin/sh
# Deterministic Pi CLI for title and next-prompt generation scenarios.
set -eu
if [ "$1" = --version ]; then
  printf '1.10.0\n'
  exit 0
fi
[ "$1" = --print ] || exit 2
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
        *'Trace WAL checkpoints'*'done'*) printf 'Check the checkpoint duration.\n' ;;
        *) exit 4 ;;
      esac
      ;;
    *'Project alpha instructions'*)
      printf 'Title: "Alpha project fix"\n'
      ;;
    *'Global custom instructions'*)
      printf 'Global custom title\n'
      ;;
    *)
      case "$prompt" in
        *'SQLite lock timeout'*)
          printf '```\nTitle: **Fix SQLite lock timeout**\n```\n'
          ;;
        *)
          printf 'Generated summary title\n'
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
    printf 'Late raced title\n'
    ;;
  ok)
    emit_ok
    ;;
  *)
    exit 3
    ;;
esac
