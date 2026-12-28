#!/bin/sh
# Validate only operator-supplied preferences and the contents allowed into each draft.
set -eu
if [ "$1" = --version ]; then
  printf '1.7.0\n'
  exit
fi
[ "$1" = --print ] || exit 2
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
    printf 'Apply the staged fix\n' ;;
  *'Global review fixture'*:fixture-review)
    case "$prompt" in *'+staged-fix'*) ;; *) exit 6 ;; esac
    printf 'TITLE: Draft review\n\nReviewed change\n' ;;
  *) exit 7 ;;
esac
