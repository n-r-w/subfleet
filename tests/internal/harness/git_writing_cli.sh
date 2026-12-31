#!/bin/sh
# Validate only operator-supplied preferences and the contents allowed into each draft.
set -eu
if [ "$1" = --version ]; then
  printf '1.7.0\n'
  exit
fi
[ "$1" = --print ] || exit 2
shift
if [ "$1" = --no-session ]; then shift; fi
[ "$1" = --mode ] && [ "$2" = json ] || exit 2
# Fixture replies are JSON-escaped text blocks in Pi's terminal assistant event.
reply() {
  printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"draft","textSignature":"{\\"phase\\":\\"commentary\\"}"},{"type":"text","text":"%s","textSignature":"{\\"phase\\":\\"final_answer\\"}"}]}}\n' "$1"
}
system= model=
while [ "$#" -gt 0 ]; do
  case "$1" in
    --system-prompt) system=$2; shift ;;
    --model) model=$2; shift ;;
  esac
  shift
done
prompt=$(/bin/cat)
case "$prompt" in
  *unstaged-debug*) exit 3 ;;
esac
case "$system:$model" in
  *'Project commit fixture'*:fixture-commit)
    case "$prompt" in *'+staged-fix'*) ;; *) exit 4 ;; esac
    case "$system" in *'Global commit fixture'*) exit 5 ;; esac
    reply 'Apply the staged fix' ;;
  *'Global review fixture'*:fixture-review)
    case "$prompt" in *'+staged-fix'*) ;; *) exit 6 ;; esac
    reply 'TITLE: Draft review\n\nReviewed change' ;;
  *) exit 7 ;;
esac
