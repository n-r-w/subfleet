#!/bin/sh
# Deterministic one-shot Pi CLI fixture for chat title generation E2E scenarios.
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
case "$mode" in
  fail)
    printf 'upstream 503 overloaded\n' >&2
    exit 1
    ;;
  gate)
    printf 'started\n' > "$dir/title-cli-started"
    while [ ! -f "$dir/title-cli-release" ]; do
      sleep 0.02
    done
    printf 'Late raced title\n'
    ;;
  ok)
    case "$system" in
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
    ;;
  *)
    exit 3
    ;;
esac
