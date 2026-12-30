#!/bin/sh
# Keep the fixture review in this case's private bin directory, even when called from a temporary directory.
set -eu
case "${0##*/}:$1" in
  gh:pr) provider=github; url=https://github.com/example/demo/pull/42 ;;
  glab:mr) provider=gitlab; url=https://gitlab.com/example/demo/-/merge_requests/43 ;;
  *) exit 2 ;;
esac
command=$2
shift 2
source= target= repo= title= draft= include_all=
while [ "$#" -gt 0 ]; do
  case "$1" in
    --head) if [ "$provider" = github ]; then source=$2; fi; shift ;;
    --source-branch) source=$2; shift ;;
    --base|--target-branch) target=$2; shift ;;
    --repo|-R) repo=$2; shift ;;
    --title) title=$2; shift ;;
    --draft) draft=yes ;;
    --all) include_all=yes ;;
    --state) if [ "$2" = all ]; then include_all=yes; fi; shift ;;
  esac
  shift
done
[ "$source" = topic ] && [ "$target" = main ] || exit 3
case "$provider:$repo" in
  github:github.com/example/demo|gitlab:https://gitlab.com/example/demo.git) ;;
  *) exit 4 ;;
esac
case "$command" in
  list)
    if [ -f "$0.open" ]; then
      if [ "$provider" = github ]; then
        printf '[{"number":42,"title":"Draft review","url":"%s","isDraft":true,"state":"OPEN","headRefName":"topic","baseRefName":"main","headRepository":{"name":"demo"},"headRepositoryOwner":{"login":"example"}}]\n' "$url"
      else
        printf '[{"iid":43,"title":"Draft review","web_url":"%s","draft":true,"state":"opened","source_branch":"topic","target_branch":"main","source_project_id":1,"target_project_id":1}]\n' "$url"
      fi
    elif [ "$include_all" = yes ] && [ -f "$0.merged" ]; then
      sha=$(/bin/cat "$0.merged")
      if [ "$provider" = github ]; then
        printf '[{"number":42,"title":"Draft review","url":"%s","isDraft":false,"state":"MERGED","headRefOid":"%s","mergedAt":"2026-12-30T10:00:00Z","updatedAt":"2026-12-30T10:00:00Z","headRefName":"topic","baseRefName":"main","headRepository":{"name":"demo"},"headRepositoryOwner":{"login":"example"}}]\n' "$url" "$sha"
      else
        printf '[{"iid":43,"title":"Draft review","web_url":"%s","draft":false,"state":"merged","sha":"%s","merged_at":"2026-12-30T10:00:00Z","updated_at":"2026-12-30T10:00:00Z","source_branch":"topic","target_branch":"main","source_project_id":1,"target_project_id":1}]\n' "$url" "$sha"
      fi
    else
      printf '[]\n'
    fi ;;
  create)
    [ "$draft" = yes ] && [ "$title" = 'Draft review' ] && [ ! -f "$0.open" ] || exit 5
    [ "$(/bin/cat)" = 'Reviewed change' ] || exit 6
    printf '%s\n' "$title" > "$0.open"
    printf '%s\n' "$url" ;;
  *) exit 7 ;;
esac
