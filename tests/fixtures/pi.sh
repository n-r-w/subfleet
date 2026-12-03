#!/bin/sh
if [ "$1" = --version ]; then
  if [ -f before-ack ]; then
    IFS= read -r action < before-ack || exit 9
    # Remove only this case's private executable after its successful probe.
    if [ "$action" = missing-after-probe ]; then /bin/rm "$0" || exit 10; fi
  fi
  printf '1.7.0\n'
  exit
fi
printf '%s\n' "$$" >> pid
# Capture only the nonsecret launch facts checked by the public cases.
mode= native_id= session_dir=
while [ "$#" -gt 0 ]; do
  case "$1" in
    --mode) mode=${2-}; [ "$#" -lt 2 ] || shift ;;
    --session-id) native_id=${2-}; [ "$#" -lt 2 ] || shift ;;
    --session-dir) session_dir=${2-}; [ "$#" -lt 2 ] || shift ;;
  esac
  shift
done
printf '%s\n' "$mode" "$native_id" "$session_dir" "${SUBFLEET_CALLER-}" "${SUBFLEET_DEPTH-}" > launch
read_prompt() {
  IFS= read -r command || return 1
  case "$command" in
    *'"type":"prompt"'*) printf '%s\n' "$command" >> submitted ;;
  esac
}
if [ -p intent-check ]; then
  # Acknowledge readiness only after installing the trap. Close can then signal TERM
  # without interrupting the drain or losing bytes that reached this peer.
  trap '' TERM
  IFS= read -r request < intent-check && [ "$request" = inspect ] || exit 11
  : > submitted
  printf 'ready\n' > intent-ready
  command=
  while IFS= read -r command || [ -n "$command" ]; do
    printf '%s\n' "$command" >> submitted
    command=
  done
  : > intent-eof
  exit
fi
read_prompt || exit 5
id=$(printf '%s\n' "$command" | /usr/bin/grep -o '"id":"[^"]*"' | /usr/bin/cut -d '"' -f 4)
message=$(printf '%s\n' "$command" | /usr/bin/grep -o '"message":"[^"]*"' | /usr/bin/cut -d '"' -f 4)
[ -n "$id" ] && [ -n "$message" ] || exit 6
printf '{"type":"response","command":"prompt","id":"unrelated","success":true}\n'
if [ -f before-ack ]; then
  IFS= read -r action < before-ack || exit 9
  case "$action" in
    exit)
      # An owned descendant holds stderr after the RPC leader exits.
      /bin/sleep 60 </dev/null >/dev/null &
      printf 'old diagnostic outside the tail\n' >&2
      /usr/bin/head -c 131072 /dev/zero | /usr/bin/tr '\000' x >&2
      printf '\nbefore acknowledgment!\ninput may have run.\n' >&2
      exit 24 ;;
    queued)
      printf '{"type":"response","command":"prompt","id":"%s","success":true,"data":{"disposition":"queued"}}\n' "$id"
      printf '%s\n' '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"unrelated prior run"}]}}' '{"type":"agent_settled","aborted":false}'
      while read_prompt; do :; done
      exit ;;
    invalid-stderr)
      printf 'backend detail: \377 and valid caf\303\251 \357\277\275\nsecond line.\n' >&2
      exit 24 ;;
    refuse) printf '{"type":"response","command":"prompt","id":"%s","success":false,"error":"refused!\\noriginal condition."}\n' "$id"; exit 25 ;;
    handled-error|handled)
      printf '%s\n' '{"type":"extension_error","extensionPath":"command:other","event":"command","error":"unrelated diagnostic"}'
      printf '%s\n' '{"type":"extension_error","extensionPath":"command:fixture","event":"input","error":"unrelated hook"}'
      if [ "$action" = handled-error ]; then
        printf '%s\n' '{"type":"extension_error","extensionPath":"command:fixture","event":"command","error":"original extension error!\nsecond line."}'
      fi
      printf '{"type":"response","command":"prompt","id":"%s","success":true,"data":{"disposition":"handled"}}\n' "$id"
      exit ;;
  esac
fi
printf '{"type":"response","command":"prompt","id":"%s","success":true}\n' "$id"
printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"working"}]}}\n'
IFS= read -r action < gate || exit 7
case "$action" in
  exit) printf 'backend detail!\nsecond line.\n' >&2; exit 23 ;;
  abort) printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"candidate"}]}}' ;;
  abort-error) printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"original assistant error!\nsecond line.","content":[]}}' ;;
  abort-marker|empty) ;;
  *) printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"%s"}]}}\n' "$message" ;;
esac
case "$action" in
  abort*) printf '%s\n' '{"type":"agent_settled","aborted":true}' ;;
  *) printf '%s\n' '{"type":"agent_settled","aborted":false}' ;;
esac
# Keep observing requests until the daemon closes stdin, including after settlement.
while read_prompt; do :; done
