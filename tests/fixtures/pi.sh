#!/bin/sh
# Release the in-flight workflow read, then keep the actor waiting until its commit is observed.
resume_gate() {
  printf 1 > workflow-resume
  IFS= read -r signal < gate && [ "$signal" = accept ] || exit 18
}
# Reproduce a large assistant message whose size comes from opaque thinking metadata.
large_assistant_failure() {
  printf '{"type":"message_end","message":{"role":"assistant","stopReason":"%s","errorMessage":"%s","content":[{"type":"thinking","thinking":"","thinkingSignature":"' "$1" "$2"
  /usr/bin/head -c 16777216 /dev/zero | /usr/bin/tr '\000' x || exit 17
  printf '"}]}}\r\n'
}
if [ "$1" = --version ]; then
  version=1.7.0
  if [ -f before-ack ]; then
    IFS= read -r action < before-ack || exit 9
    # Remove only this case's private executable after its successful probe.
    if [ "$action" = missing-after-probe ]; then /bin/rm "$0" || exit 10; fi
    if [ "$action" = control-workflow-first ] && [ -s version-probes ]; then resume_gate; fi
    if [ "$action" = control-reprobe ] && [ -s version-probes ]; then version=1.7.1; fi
    case "$action" in control*) printf 'probe\n' >> version-probes ;; esac
  fi
  printf '%s\n' "$version"
  exit
fi
# Skip fixture evidence writes during bare catalog probes (--no-session without --session-id).
probe_no_session=false
probe_has_session_id=false
for arg in "$@"; do
  case "$arg" in
    --no-session) probe_no_session=true ;;
    --session-id|--session-id=*) probe_has_session_id=true ;;
  esac
done
if [ "$probe_no_session" = true ] && [ "$probe_has_session_id" = false ]; then
  exit 1
fi
printf '%s\n' "$$" >> pid
printf '%s' "$SUBFLEET_SESSION_ID" > session-id
action=
if [ -f before-ack ]; then IFS= read -r action < before-ack || exit 9; fi
if [ "$action" = control-fork ]; then printf '%s\n' "$@" > fork-argv; fi
# Capture only the nonsecret launch facts checked by the public cases.
mode= native_id= session_dir= model= subagent= fork= persistent=true
while [ "$#" -gt 0 ]; do
  case "$1" in
    --mode) mode=${2-}; [ "$#" -lt 2 ] || shift ;;
    --session-id) native_id=${2-}; [ "$#" -lt 2 ] || shift ;;
    --session-dir) session_dir=${2-}; [ "$#" -lt 2 ] || shift ;;
    --model) model=${2-}; [ "$#" -lt 2 ] || shift ;;
    --subagent) subagent=${2-}; [ "$#" -lt 2 ] || shift ;;
    --name) [ "$#" -lt 2 ] || shift ;;
    --fork) fork=${2-}; [ "$#" -lt 2 ] || shift ;;
    --) break ;;
    --no-session) persistent=false ;;
  esac
  shift
done
printf '%s\n' "$mode" "$native_id" "$session_dir" "${SUBFLEET_CALLER-}" "${SUBFLEET_DEPTH-}" "$subagent" > launch
if [ "$action" = control-fork ]; then
  transcript="$session_dir/$native_id.jsonl"
  if [ -n "$fork" ]; then
    # Pi refuses to fork over an existing target before starting RPC.
    if [ -f "$transcript" ]; then printf 'Session already exists with id %s\n' "$native_id" >&2; exit 1; fi
    [ "$fork" = ./fork-source.jsonl ] && [ -f "$fork" ] || exit 15
    /bin/mkdir -p "$session_dir" || exit 14
    printf '{"type":"session","version":3,"id":"%s","cwd":"%s","timestamp":"2026-01-01T00:00:00.000Z","parentSession":"fixture-source"}\n' "$native_id" "$PWD" > "$transcript"
    /usr/bin/tail -n +2 "$fork" >> "$transcript" || exit 15
  else
    /usr/bin/grep -Fq 'test-owned fork context' "$transcript" || exit 16
  fi
fi
read_prompt() {
  IFS= read -r command || return 1
  case "$command" in
    *'"type":"get_commands"'*)
      if [ "$action" = control-before-input ]; then
        # The daemon has reserved this session but cannot submit until command discovery completes.
        : > submitted
        IFS= read -r signal < gate && [ "$signal" = accept ] || exit 18
        action=control
      fi
      id=$(printf '%s\n' "$command" | /usr/bin/grep -o '"id":"[^"]*"' | /usr/bin/cut -d '"' -f 4)
      printf '{"type":"response","command":"get_commands","id":"%s","success":true,"data":{"commands":[{"name":"fixture","source":"extension"},{"name":"template","source":"template"},{"name":"skill:review","source":"skill"}]}}\n' "$id"
      read_prompt || return 1 ;;
    *'"type":"get_session_stats"'*)
      id=$(printf '%s\n' "$command" | /usr/bin/grep -o '"id":"[^"]*"' | /usr/bin/cut -d '"' -f 4)
      if [ "$action" = control-context ]; then
        if [ -f "$session_dir/$native_id.jsonl" ]; then
          printf '{"type":"response","command":"get_session_stats","id":"%s","success":true,"data":{"assistantMessages":1,"tokens":{"input":20000,"output":12000,"cacheRead":8000,"cacheWrite":2000,"total":42000},"cost":0.125,"contextUsage":{"tokens":null,"contextWindow":100000}}}\n' "$id"
        else
          printf '{"type":"response","command":"get_session_stats","id":"%s","success":true,"data":{"assistantMessages":0,"tokens":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"total":0},"cost":0,"contextUsage":{"tokens":null,"contextWindow":100000}}}\n' "$id"
        fi
      else
        printf '{"type":"response","command":"get_session_stats","id":"%s","success":true,"data":{}}\n' "$id"
      fi
      read_prompt || return 1 ;;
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
[ -n "$id" ] || exit 6
printf '{"type":"response","command":"prompt","id":"unrelated","success":true}\n'
if [ -n "$action" ]; then
  case "$action" in
    control*)
      native_state=$action
      # This peer processes the next RPC while a streaming turn is still active.
      printf '%s\n' "$model" > launch-model
      busy=false
      while :; do
        id=$(printf '%s\n' "$command" | /usr/bin/grep -o '"id":"[^"]*"' | /usr/bin/cut -d '"' -f 4)
        case "$command" in
          *'"type":"get_state"'*)
            if [ "$action" = control-binding-first ]; then resume_gate; fi
            printf '%s\n' get_state >> native-probes
            transcript="$session_dir/$native_id.jsonl"
            if [ "$persistent" = false ]; then
              printf '{"type":"response","command":"get_state","id":"%s","success":true,"data":{"sessionId":"%s","messageCount":0}}\n' "$id" "$native_id"
            elif [ "$native_state" = control-missing ] || [ ! -f "$transcript" ]; then
              printf '{"type":"response","command":"get_state","id":"%s","success":true,"data":{"sessionId":"%s","sessionFile":"%s","messageCount":0}}\n' "$id" "$native_id" "$transcript"
            else
              case "$native_state" in
                control-wrong)
                  transcript="$session_dir/unrelated.jsonl"
                  printf '%s\n' '{"type":"session","version":3,"id":"unrelated","cwd":"/wrong"}' > "$transcript" ;;
                control-fresh)
                  transcript="$session_dir/fresh.jsonl"
                  printf '{"type":"session","version":3,"id":"%s","cwd":"%s","timestamp":"2099-01-01T00:00:00.000Z"}\n' "$native_id" "$PWD" > "$transcript" ;;
              esac
              if [ "$native_state" = control-compacting ]; then
                printf '{"type":"response","command":"get_state","id":"%s","success":true,"data":{"sessionId":"%s","sessionFile":"%s","messageCount":2,"isCompacting":true}}\n' "$id" "$native_id" "$transcript"
              elif [ "$action" = control-context ]; then
                printf '{"type":"response","command":"get_state","id":"%s","success":true,"data":{"sessionId":"%s","sessionFile":"%s","messageCount":2,"model":{"provider":"fixture","id":"fixture-model","contextWindow":100000}}}\n' "$id" "$native_id" "$transcript"
              else
                printf '{"type":"response","command":"get_state","id":"%s","success":true,"data":{"sessionId":"%s","sessionFile":"%s","messageCount":2}}\n' "$id" "$native_id" "$transcript"
              fi
            fi ;;
          *'"type":"abort"'*)
            printf '%s\n' "$command" >> aborted
            case "$message" in
              exit-on-abort|no-ack-exit) printf 'independent exit!\nsecond line.\n' >&2; exit 24 ;;
              eof-on-abort|complete-eof-on-abort)
                if [ "$message" = complete-eof-on-abort ]; then
                  printf '%s\n' '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"natural answer"}]}}'
                  printf '%s' '{"type":"agent_settled","aborted":false}'
                fi
                # Close stdout without exiting; keep stdin open until the daemon releases the peer.
                exec 1>&-
                while read_prompt; do :; done
                exit 0 ;;
              large-on-abort)
                large_assistant_failure aborted 'Request aborted by caller!\nlarge provider cancellation.'
                printf '%s\n' '{"type":"agent_settled","aborted":true}'
                printf '{"type":"response","command":"abort","id":"%s","success":true}\n' "$id"
                busy=false
                read_prompt || exit 0
                continue ;;
              fail-on-abort)
                printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"provider failed!\nsecond line.","content":[]}}';;
            esac
            printf '%s\n' '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"drained"}]}}'
            case "$message" in
              race) printf '%s\n' '{"type":"agent_settled","aborted":false}' ;;
              *) printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"aborted","errorMessage":"Request aborted by caller!\nprovider canceled.","content":[]}}' '{"type":"agent_settled","aborted":true}' ;;
            esac
            printf '{"type":"response","command":"abort","id":"%s","success":true}\n' "$id"
            busy=false ;;
          *'"type":"prompt"'*)
            message=$(printf '%s\n' "$command" | /usr/bin/grep -o '"message":"[^"]*"' | /usr/bin/cut -d '"' -f 4)
            # Assignment probes keep the JSON envelope in submitted and echo just the task.
            case "$command" in
              *'"message":"probe:'*|*' | probe:'*|*' native turn"'*)
                printf '%s' "$SUBFLEET_SESSION_ID" > session-id
                printf '%s\n' "$command" > delivered
                case "$command" in *' | probe:'*) message=${command##* | }; message=${message%%\"*} ;; esac ;;
              *' | no-ack"'*) message=no-ack ;;
              *' | refuse"'*) message=refuse ;;
              *'\n\nhold"'*) message=hold ;;
            esac
            if [ "$action" = control-gated ]; then
              IFS= read -r signal < gate && [ "$signal" = accept ] || exit 18
              action=control
            fi
            if [ "$message" = no-ack ] || [ "$message" = no-ack-exit ]; then
              busy=true
            elif [ "${message#probe:}" = overlap ] && [ "$busy" = true ]; then
              printf '{"type":"response","command":"prompt","id":"%s","success":true,"data":{"disposition":"started"}}\n' "$id"
              printf '%s\n' '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"unattributable"}]}}' '{"type":"agent_settled"}'
              busy=false
            elif [ "$message" = refuse ]; then
              printf '{"type":"response","command":"prompt","id":"%s","success":false,"error":"refused!\\noriginal condition."}\n' "$id"
            else
              if [ "$action" != control-missing ] && [ "$persistent" = true ] && [ ! -f "$session_dir/$native_id.jsonl" ]; then
                /bin/mkdir -p "$session_dir" || exit 14
                printf '{"type":"session","version":3,"id":"%s","cwd":"%s","timestamp":"2026-01-01T00:00:00.000Z"}\n' "$native_id" "$PWD" > "$session_dir/$native_id.jsonl"
                printf '%s\n' '{"type":"message","message":{"role":"user","content":"test-owned context"}}' >> "$session_dir/$native_id.jsonl"
              fi
              if [ "$busy" = true ]; then
                case "$command" in *'"streamingBehavior":"steer"'*) ;; *) exit 12 ;; esac
                if [ "$message" = probe:unspecified ]; then
                  printf '{"type":"response","command":"prompt","id":"%s","success":true}\n' "$id"
                  read_prompt || exit 0
                  continue
                fi
                competing='{"type":"queue_update","steering":["expanded fixture input"],"followUp":["other work"]}'
                if [ "$message" = probe:occupied ]; then
                  printf '%s\n' "$competing"
                else
                  printf '%s\n' '{"type":"queue_update","steering":["expanded fixture input"],"followUp":[]}'
                fi
                printf '{"type":"response","command":"prompt","id":"%s","success":true,"data":{"disposition":"queued"}}\n' "$id"
                case "$message" in
                  queue-hold|probe:occupied|probe:compete)
                    if [ "$message" = probe:compete ]; then printf '%s\n' "$competing"; fi
                    read_prompt || exit 0
                    continue ;;
                esac
                printf '%s\n' '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"previous answer"}]}}'
                if [ "$message" = undelivered ]; then
                  printf '%s\n' '{"type":"agent_settled","aborted":false}'
                  busy=false
                  read_prompt || exit 0
                  continue
                fi
                printf '%s\n' '{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":"expanded fixture input"}]}}'
                printf '%s\n' '{"type":"message_end","message":{"role":"toolResult","toolCallId":"prior-tool"}}'
                printf '%s\n' '{"type":"queue_update","steering":[],"followUp":[]}' '{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":"expanded fixture input"}]}}'
                if [ "$message" = background-after-steer ]; then
                  printf '%s\n' '{"type":"entry_appended","entry":{"type":"custom_message","customType":"background-task-result","content":"failed child","details":{"taskId":"nested","status":"failed"}}}'
                  printf '%s\n' '{"type":"entry_appended","entry":{"type":"custom_message","customType":"background-task-result","content":"original background answer","details":{"taskId":"background-prior","toolName":"bash","status":"completed","summary":"original background answer"}}}'
                fi
              else
                printf '{"type":"response","command":"prompt","id":"%s","success":true,"data":{"disposition":"started"}}\n' "$id"
              fi
              case "$message" in
                background-before-steer)
                  busy=true
                  printf '%s\n' \
                    '{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"toolCall","id":"script","name":"codemode","arguments":{}},{"type":"toolCall","id":"original-shell","name":"bash","arguments":{"command":"prior work"}}]}}' \
                    '{"type":"tool_execution_start","toolCallId":"script/0","parentToolCallId":"script","toolName":"read","args":{"path":"notes"}}' \
                    '{"type":"tool_execution_end","toolCallId":"script/0","parentToolCallId":"script","toolName":"read","result":{"content":[{"type":"text","text":"read output"}]}}' \
                    '{"type":"tool_execution_start","toolCallId":"script/1","parentToolCallId":"script","toolName":"bash","args":{"command":"prior work"}}' \
                    '{"type":"tool_execution_end","toolCallId":"script/1","parentToolCallId":"script","toolName":"bash","result":{"structuredContent":{"backgrounded":true,"task_id":"nested"}}}' \
                    '{"type":"message_end","message":{"role":"toolResult","toolCallId":"script","toolName":"codemode","content":[{"type":"text","text":"returned"}]}}' \
                    '{"type":"tool_execution_end","toolCallId":"original-shell","toolName":"bash","result":{"structuredContent":{"backgrounded":true,"task_id":"background-prior"}}}' ;;
                '/template busy native turn')
                  busy=true
                  printf '%s\n' '{"type":"queue_update","steering":[],"followUp":["other work"]}' ;;
                '/skill:review native turn'|'/template native turn'|hold|race|exit-on-abort|fail-on-abort|eof-on-abort|complete-eof-on-abort|large-on-abort) busy=true ;;
                large-native-error)
                  large_assistant_failure error 'provider failed'
                  printf '%s\n' '{"type":"agent_settled","aborted":false}'
                  busy=false ;;
                large-retry)
                  large_assistant_failure error 'WebSocket closed 1000'
                  printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"recovered answer"}]}}'
                  printf '%s\n' '{"type":"agent_settled","aborted":false}'
                  busy=false ;;
                *)
                  answer=$message
                  if [ "$action" = control-distinct-answer ]; then
                    answer="ANSWER-$message"
                    if [ "$message" = RECORDED_QUESTION ]; then
                      answer=ARCHIVED_REPLY
                      printf '%s\n' \
                        '{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"toolCall","id":"replay-first","name":"InspectNotes","arguments":{"command":"printf archived","label":"REPLAY_COMMAND_DETAIL"}},{"type":"toolCall","id":"replay-second","name":"CheckReport","arguments":{"path":"notes/report.md","options":{"include":false,"revision":9007199254740993,"tags":["REPLAY_MCP_DETAIL",null,0.1234567890123456789]}}}]}}' \
                        '{"type":"message_end","message":{"role":"toolResult","toolCallId":"replay-second","isError":true,"content":[{"type":"text","text":"PI_ERROR"},{"type":"text","text":"PI_ERROR_DETAIL"}]}}' \
                        '{"type":"message_end","message":{"role":"toolResult","toolCallId":"replay-first","isError":false,"content":[{"type":"text","text":"PI_SUCCESS"},{"type":"image","data":"AAAA","mimeType":"image/png"}],"details":{"nested":{"orchestrator_token":"sfo_pi_owner","value":9007199254740993}}}}'
                    elif [ "$message" = LIVE_MARKER ]; then
                      printf '%s\n' \
                        '{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"toolCall","id":"replay-first","name":"read","arguments":{"path":"notes/live.md","offset":12,"label":"LIVE_FILE_DETAIL"}}]}}' \
                        '{"type":"message_end","message":{"role":"toolResult","toolCallId":"replay-first","isError":false}}'
                    fi
                  fi
                  if [ "$action" = control-context ]; then
                    case "$message" in
                      report)
                        printf '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","usage":{"input":20000,"output":12000,"cacheRead":8000,"cacheWrite":2000,"totalTokens":42000,"cost":{"total":0.125}},"content":[{"type":"text","text":"%s"}]}}\n' "$answer" ;;
                      compact)
                        printf '%s\n' '{"type":"compaction_end","aborted":false,"result":{"summary":"compacted"}}'
                        printf '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"%s"}]}}\n' "$answer" ;;
                      stream-metrics)
                        while IFS= read -r step < gate; do
                          case "$step" in
                            usage)
                              printf '%s\n' '{"type":"entry_appended","entry":{"type":"usage","usage":{"input":1000,"output":200,"cacheRead":300,"cacheWrite":0,"totalTokens":1500,"cost":{"total":0.015}}}}' ;;
                            metrics)
                              printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","usage":{"input":20000,"output":12000,"cacheRead":8000,"cacheWrite":2000,"totalTokens":42000,"cost":{"total":0.125}},"content":[]}}' ;;
                            clear)
                              printf '%s\n' '{"type":"compaction_end","aborted":false,"result":{"summary":"compacted"}}' ;;
                            finish)
                              printf '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"%s"}]}}\n' "$answer"
                              break ;;
                            *) exit 19 ;;
                          esac
                        done ;;
                      *)
                        printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"%s"}]}}\n' "$answer" ;;
                    esac
                  else
                    printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"%s"}]}}\n' "$answer"
                  fi
                  printf '%s\n' '{"type":"agent_settled","aborted":false}'
                  busy=false ;;
              esac
            fi ;;
          *) exit 13 ;;
        esac
        read_prompt || exit 0
      done ;;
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
      case "$command" in *'"message":"/fixture sample"'*) ;; *) exit 18 ;; esac
      printf '%s\n' '{"type":"extension_error","extensionPath":"command:other","event":"command","error":"unrelated diagnostic"}'
      printf '%s\n' '{"type":"extension_error","extensionPath":"command:fixture","event":"input","error":"unrelated hook"}'
      if [ "$action" = handled-error ]; then
        printf '%s\n' '{"type":"extension_error","extensionPath":"command:fixture","event":"command","error":"original extension error!\nsecond line."}'
      fi
      printf '{"type":"response","command":"prompt","id":"%s","success":true,"data":{"disposition":"handled"}}\n' "$id"
      exit ;;
  esac
fi
[ -n "$message" ] || exit 6
printf '{"type":"response","command":"prompt","id":"%s","success":true}\n' "$id"
printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"working"}]}}\n'
IFS= read -r action < gate || exit 7
case "$action" in
  exit) printf 'backend detail!\nsecond line.\n' >&2; exit 23 ;;
  abort) printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"candidate"}]}}' ;;
  abort-error) printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"original assistant error!\nsecond line.","content":[]}}' ;;
  workflow-inspection)
    printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"toolCall","id":"inspect","name":"mcp__subfleet__workflow_inspect","arguments":{"run_id":"fixture-run"}}]}}'
    printf '%s%12000s%s%12000s%s\n' \
      '{"type":"tool_execution_end","toolCallId":"inspect","toolName":"mcp__subfleet__workflow_inspect","result":{"details":{"server":"subfleet","tool":"workflow_inspect"},"content":[{"type":"text","text":"shortened"}],"structuredContent":{"content":[],"structuredContent":{"run_id":"fixture-run","stage":{"id":"plan","goal":"' \
      '' 'middle-sentinel' '' '"}}}}}'
    printf '%s\n' \
      '{"type":"message_end","message":{"role":"toolResult","toolCallId":"inspect","content":[{"type":"text","text":"shortened"}]}}' \
      '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"done"}]}}' ;;
  workflow-transition)
    # The test sends the real run ID after the transition has been committed through MCP.
    IFS= read -r run < gate || exit 7
    printf '{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"toolCall","id":"transition","name":"mcp__subfleet__workflow_transition","arguments":{"run_id":"%s","revision":1,"to":"done","basis":"finished"}},{"type":"toolCall","id":"find","name":"mcp__subfleet__workflow_find","arguments":{}},{"type":"toolCall","id":"list","name":"mcp__subfleet__workflow_list","arguments":{}},{"type":"toolCall","id":"refused","name":"mcp__subfleet__workflow_transition","arguments":{"to":"missing"}}]}}\n' "$run"
    printf '%s\n' \
      '{"type":"message_end","message":{"role":"toolResult","toolCallId":"transition","content":[{"type":"text","text":"transition confirmed"}]}}' \
      '{"type":"message_end","message":{"role":"toolResult","toolCallId":"find","content":[{"type":"text","text":"{\"runs\":[]}"}]}}' \
      '{"type":"message_end","message":{"role":"toolResult","toolCallId":"list","content":[{"type":"text","text":"{\"workflows\":[{\"id\":\"sample\",\"description\":\"Delegated workflow\"}]}"}]}}' \
      '{"type":"tool_execution_end","toolCallId":"refused","toolName":"mcp__subfleet__workflow_transition","result":{"details":{"server":"subfleet","tool":"workflow_transition"},"structuredContent":{"content":[{"type":"text","text":"Native failure from Pi.\nTry a different stage."}],"structuredContent":{"error":"Native failure from Pi.\nTry a different stage."},"isError":true}}}' \
      '{"type":"message_end","message":{"role":"toolResult","toolCallId":"refused","toolName":"mcp__subfleet__workflow_transition","isError":true,"content":[{"type":"text","text":"Native failure from Pi.\nTry a different stage."}]}}' \
      '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"done"}]}}' ;;
  wait-history)
    # Model native waits with unknown IDs and same-role siblings learned from status.
    printf '%s\n' \
      '{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"toolCall","id":"wait-stop","name":"mcp__subfleet__subagent_wait","arguments":{"session_ids":["sf-stopped"],"mode":"all","timeout_seconds":3}}]}}' \
      '{"type":"message_end","message":{"role":"toolResult","toolCallId":"wait-stop","content":[{"type":"text","text":"{\"results\":[{\"session_id\":\"sf-stopped\",\"outcome\":\"stopped\",\"stopped_by\":\"user\"}]}"}]}}' \
      '{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"toolCall","id":"wait-inactive","name":"mcp__subfleet__subagent_wait","arguments":{"session_ids":["sf-stopped"],"mode":"any","timeout_seconds":3}}]}}' \
      '{"type":"message_end","message":{"role":"toolResult","toolCallId":"wait-inactive","content":[{"type":"text","text":"{\"results\":[],\"inactive_session_ids\":[\"sf-stopped\"],\"notice\":\"fixture notice\"}"}]}}' \
      '{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"toolCall","id":"sibling-status","name":"mcp__subfleet__subagent_status","arguments":{}}]}}' \
      '{"type":"message_end","message":{"role":"toolResult","toolCallId":"sibling-status","content":[{"type":"text","text":"{\"sessions\":[{\"session_id\":\"sf-1\",\"subagent\":\"coder\"},{\"session_id\":\"sf-2\",\"subagent\":\"coder\"}]}"}]}}' \
      '{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"toolCall","id":"wait-siblings","name":"mcp__subfleet__subagent_wait","arguments":{"session_ids":["sf-1","sf-2"]}}]}}' \
      '{"type":"message_end","message":{"role":"toolResult","toolCallId":"wait-siblings","content":[{"type":"text","text":"{\"results\":[{\"session_id\":\"sf-2\",\"outcome\":\"completed\"}],\"inactive_session_ids\":[\"sf-1\"]}"}]}}' \
      '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"WAIT_HISTORY_READY"}]}}' ;;
  abort-marker|empty) ;;
  *) printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"%s"}]}}\n' "$message" ;;
esac
case "$action" in
  abort*) printf '%s\n' '{"type":"agent_settled","aborted":true}' ;;
  *) printf '%s\n' '{"type":"agent_settled","aborted":false}' ;;
esac
# Keep observing requests until the daemon closes stdin, including after settlement.
while read_prompt; do :; done
