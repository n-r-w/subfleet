#!/usr/bin/env node
// A managed RPC peer with published image counts, a provider byte budget and a gated first reply.
import {spawn} from 'node:child_process';
import {createHash} from 'node:crypto';
import {EventEmitter} from 'node:events';
import {pathToFileURL} from 'node:url';
import {existsSync, readFileSync, writeFileSync, watch} from 'node:fs';
import {createInterface} from 'node:readline';
import {join, dirname} from 'node:path';

if (process.argv.includes('--version')) {
  console.log('1.10.0');
  process.exit(0);
}
if (process.argv.includes('--no-session')) {
  const probesDir = new URL('probes/', import.meta.url);
  if (existsSync(probesDir)) {
    writeFileSync(new URL('probes/pi.log', import.meta.url), 'probe\n', {flag: 'a'});
  }
  const probeModel = {
    contextWindow: 32000,
    provider: 'local',
    id: 'fixture',
    input: ['text', 'image'],
    reasoning: true,
    inputLimits: {images: {maxPerRequest: 1}},
  };
  for await (const input of createInterface({input: process.stdin})) {
    const req = JSON.parse(input);
    if (req.type === 'get_available_models') {
      console.log(JSON.stringify({
        type: 'response',
        id: req.id,
        command: req.type,
        success: true,
        data: {models: [probeModel]},
      }));
    }
  }
  process.exit(0);
}
// Capture the native extension selection and managed tool-filter config before proving bridge readiness.
const extensions = process.argv.flatMap((arg, index) => arg === '--extension' ? [process.argv[index + 1]] : []);
writeFileSync(new URL('queue-extensions.json', import.meta.url),
  JSON.stringify({isolated: process.argv.includes('--no-extensions'), extensions}));
const extension = extensions.find(arg => arg.endsWith('/subfleet.js'));
const config = JSON.parse(readFileSync(extension, 'utf8').split('\n')[0].slice('const config = '.length,-1));
writeFileSync(new URL('queue-tools.json', import.meta.url), JSON.stringify({
  has_tools: Boolean(config.hasTools),
  tools: config.tools ?? [],
  exclude_tools: config.excludeTools ?? [],
  argv_has_tools: process.argv.includes('--tools'),
  argv_has_exclude_tools: process.argv.includes('--exclude-tools'),
}));
const bridge = spawn(process.env.QUEUE_CLIENT,config.args,{stdio:['pipe','pipe','inherit']});
const replies = createInterface({input:bridge.stdout})[Symbol.asyncIterator]();
async function call(id,method,params) {
  bridge.stdin.write(JSON.stringify({jsonrpc:'2.0',id,method,params})+'\n');
  for (;;) {
    const reply = JSON.parse((await replies.next()).value);
    if (reply.id === id) return reply.result;
  }
}
await call(1,'initialize',{protocolVersion:'2025-11-25',capabilities:{},clientInfo:{name:'pi',version:'1.10.0'}});
bridge.stdin.write('{"jsonrpc":"2.0","method":"notifications/initialized"}\n');
const listed = (await call(2,'tools/list',{})).tools;
const privateWait = listed.some(t=>t.name==='subagent_wait');
const isMemory = name => name.startsWith('memory_');
const tools = listed.filter(t=>t.name!=='subagent_wait' && !isMemory(t.name)).map(t=>'mcp__subfleet__'+t.name);
const deferred = listed.filter(t=>isMemory(t.name)).map(t=>'mcp__subfleet__'+t.name);
const line = obj => console.log(JSON.stringify(obj));
line({type:'extension_ui_request',method:'notify',id:'ready',notifyType:'info',
  message:JSON.stringify({nonce:config.nonce,type:'readiness',tools,deferred,private_wait:privateWait,wake_command:config.wakeCommand})});
const sessionId = process.argv[process.argv.indexOf('--session-id')+1];
const attachments = existsSync('workbench-attachments');
let model = {contextWindow:32000,provider:'local',id:'fixture',input:['text','image'],
  inputLimits:{images:attachments ? {maxPerMessage:2} : {maxPerRequest:1},maxRequestBytes:attachments ? 4096 : 350}};
const resumed = existsSync('history');
const writes = [];
const manualCompaction = existsSync('manual-compact');
let statsTokens = 12;
let active = false;
let thinkingLevel = 'high';
let steeringEvidence = false;
let steerReads = 0;
function settle(compaction) {
  active = false;
  if (manualCompaction) statsTokens = 456;
  const usage = compaction
    ? {input:15000,output:6000,cacheRead:8000,cacheWrite:2000,totalTokens:31000,cost:{total:0.08}}
    : {totalTokens:456};
  line({type:'message_end',message:{role:'assistant',content:[{type:'text',text:'done'}],usage,stopReason:'stop'}});
  if (compaction) {
    const aborted = compaction === 'cancel compaction';
    line({type:'compaction_end',reason:'threshold',aborted,willRetry:false,
      result:aborted ? undefined : {summary:'short',tokensBefore:31000}});
  }
  line({type:'agent_settled',aborted:false});
}
// Start a native observation and return a writer for its terminal MCP result.
function mcpStart(tool, args = {}, server = 'subfleet', toolCallId = tool) {
  const toolName = 'mcp__' + server + '__' + tool;
  const details = {server,tool};
  line({type:'tool_execution_start',toolCallId,toolName,args});
  return (payload, isError) => {
    const plain = typeof payload === 'string';
    const content = [{type:'text',text:plain ? payload : JSON.stringify(payload)}];
    const structured = plain ? {} : {structuredContent:payload};
    line({type:'tool_execution_end',toolCallId,toolName,
      result:{content,details,structuredContent:{content,...structured,isError}}});
    line({type:'message_end',message:{role:'toolResult',toolCallId,toolName,content,details,isError}});
  };
}

// Arm the watcher before emitting the native events that let the test release it.
function correlationGate(path) {
  return new Promise(resolve => {
    const gate = watch('.', (_, name) => {
      if (name !== path) return;
      gate.close();
      resolve();
    });
  });
}

// Correlate native observations with real MCP workflow and delegation effects.
async function correlateTools() {
  const effects = correlationGate('commit-tools');
  const delegation = correlationGate('start-child');
  const activate = {workflow_id:'sample'};
  const start = {subagent:'worker',cwd:process.cwd(),description:'correlation',prompt:'quick answer'};
  const activated = mcpStart('workflow_activate', activate);
  const started = mcpStart('subagent_start', start);
  mcpStart('subagent_start', start, 'other', 'foreign-start')({session_id:'elsewhere'}, false);

  await effects;
  const invoke = (id, name, args) => call(id, 'tools/call', {name,arguments:args});
  const init = await invoke(3,'init',{});
  const orchestrator_token = init.structuredContent.orchestrator_token;
  const run = await invoke(4,'workflow_activate',{...activate,orchestrator_token});
  activated(run.structuredContent, run.isError);
  // The page boundary requires the native activation result before the next MCP call.
  await delegation;
  const child = await invoke(5,'subagent_start',{...start,orchestrator_token});
  started(child.structuredContent, child.isError);
  const {run_id,revision} = run.structuredContent;
  const transition = {run_id,revision,to:'missing',basis:'attempted move',orchestrator_token};
  mcpStart('workflow_transition', transition, 'other', 'foreign-transition')({status:'kept'}, false);
  const failed = mcpStart('workflow_transition', transition);
  const rejected = await invoke(6,'workflow_transition',transition);
  failed({error:'Native failure from Pi.\nTry a different stage.'}, true);
  if (!rejected.isError) throw Error('missing workflow refusal');
  await invoke(7,'workflow_transition',{...transition,to:'also-missing'});
  for (const [index,tool] of ['workflow_inspect','workflow_find','workflow_list'].entries()) {
    const args = tool === 'workflow_list' ? {} : {orchestrator_token,...(tool === 'workflow_inspect' ? {run_id} : {})};
    const result = await invoke(8+index,tool,args);
    mcpStart(tool)(result.structuredContent, result.isError);
  }
  settle();
}
// Use separate gates for a progress-only change and the terminal entries.
function backgroundCommands() {
  const progress = (waiting, commands) => line({type:'extension_ui_request',method:'notify',id:'progress',notifyType:'info',
    message:JSON.stringify({nonce:config.nonce,type:'progress',waiting,commands,subagents:0})});
  const launch = (id, parentToolCallId) => {
    const command = id === 'script/2' ? 'echo ' + 'x'.repeat(500) : 'same command';
    const args = {command,background:true};
    line({type:'tool_execution_start',toolCallId:id,parentToolCallId,toolName:'bash',args});
    line({type:'tool_execution_end',toolCallId:id,parentToolCallId,toolName:'bash',result:{
      content:[{type:'text',text:'launch receipt'}],structuredContent:{backgrounded:true,task_id:`bg-${id}`}}});
  };
  const result = (id, status, output) => line({type:'entry_appended',entry:{type:'custom_message',
    customType:'background-task-result',content:output,details:{taskId:`bg-${id}`,toolName:'bash',label:'same command',status,durationMs:1,
      ...(status==='failed'?{error:output}:{summary:output})}}});
  const release = watch('.', (_, name) => {
    if (!active) { release.close(); return; }
    if (name === 'background-park') progress(true, 5);
    if (name === 'background-results') {
      release.close();
      line({type:'entry_appended',entry:{type:'custom_message',customType:'subfleet-subagent-result',content:'unrelated result'}});
      result('script/2','failed','child failure');
      result('script/1','completed','child success');
      result('three','failed','shell failure');
      result('two','completed','');
      result('one','completed','shell success');
      settle();
    }
  });
  line({type:'tool_execution_start',toolCallId:'script',toolName:'codemode',args:{}});
  launch('script/1','script');
  launch('script/2','script');
  line({type:'tool_execution_end',toolCallId:'script',toolName:'codemode',result:{content:[{type:'text',text:'returned'}]}});
  for (const id of ['one','two','three']) launch(id);
  progress(false, 5);
}
// Run the installed coordinator against the peer's lifecycle events and a gated background result.
async function parkSteeringReply() {
  const installed = pathToFileURL(join(dirname(extension),'rpc_coordinator.js'));
  const {getOrCreateRpcBackgroundCoordinator} = await import(installed);
  const hooks = new EventEmitter();
  const on = (kind, callback) => {
    hooks.on(kind, callback);
    return () => hooks.off(kind, callback);
  };
  const coordinator = getOrCreateRpcBackgroundCoordinator({on,events:{on,emit:hooks.emit.bind(hooks)}});
  coordinator.selectManagedPolicy();
  const unsub = coordinator.subscribe(snapshot => line({type:'extension_ui_request',method:'notify',id:'steer-wait',notifyType:'info',
    message:JSON.stringify({nonce:config.nonce,type:'progress',...snapshot})}));
  const abort = new AbortController();
  const ctx = {mode:'rpc',signal:abort.signal,abort:() => abort.abort(),hasPendingMessages:() => false};
  hooks.emit('agent_start', {}, ctx);
  const job = coordinator.attach('command').open('steer-background', {});
  const release = correlationGate('continue-steering');
  const message = {role:'assistant',content:[{type:'text',text:'background continuation'}],stopReason:'stop'};
  const ended = {type:'agent_end',messages:[message]};
  hooks.emit('agent_end', ended);
  line(ended);
  const continuation = hooks.listeners('agent_before_settle')[0]({outcome:'completed',continue:false,entries:[]}, ctx);
  release.then(async () => {
    job.publish({customType:'background-task-result',content:'background completed'});
    if (!(await continuation)?.continue) throw Error('coordinator did not continue the original reply');
    hooks.emit('agent_settled');
    unsub();
    settle();
  });
}
const gate = watch('.',(_,name)=>{
  if (name!=='finish') return;
  gate.close();
  settle();
});
for await (const input of createInterface({input:process.stdin})) {
  const req = JSON.parse(input);
  const reply = data => line({type:'response',id:req.id,command:req.type,success:true,data});
  switch (req.type) {
    case 'get_session_stats': reply({contextUsage:{tokens:statsTokens,contextWindow:32000}}); break;
    case 'compact': {
      if (!manualCompaction || active || 'message' in req) throw Error('unexpected manual compaction');
      writes.push({command:req.type});
      writeFileSync('writes.json',JSON.stringify(writes));
      if (existsSync('refuse-compact')) {
        line({type:'compaction_end',reason:'manual',aborted:false,willRetry:false});
        line({type:'response',id:req.id,command:req.type,success:false,error:'Already compacted'});
        break;
      }
      statsTokens = null;
      // A provider can drop vision before the next submission refreshes the active model.
      if (existsSync('tighten-after-compact')) model = {...model,input:['text']};
      line({type:'compaction_end',reason:'manual',aborted:false,willRetry:false,result:{summary:'short'}});
      reply();
      break;
    }
    case 'get_state': {
      const pendingMessageCount = steeringEvidence && ++steerReads === 1 ? 1 : 0;
      reply({model,thinkingLevel,isStreaming:active,pendingMessageCount,messageCount:resumed ? 2 : 0,sessionId,sessionFile:process.cwd()+'/history'});
      break;
    }
    case 'get_available_models': reply({models:[model]}); break;
    case 'get_available_thinking_levels': reply({levels:['high','low']}); break;
    case 'set_thinking_level': thinkingLevel = req.level; reply(); break;
    case 'get_commands': reply({commands:[
      {source:'extension',name:'fixture',description:'Run fixture'},
      {source:'extension',name:config.wakeCommand},
      {source:'prompt',name:'template'},
      ...(writes.at(-1)?.text!=='C'?[{source:'skill',name:'skill:review',description:'Review changes'}]:[])
    ]}); break;
    case 'steer': {
      if (steeringEvidence) {
        writes.push({command:req.type,text:req.message,readiness_reads:steerReads});
        writeFileSync('writes.json',JSON.stringify(writes));
        line({type:'queue_update',steering:[req.message],followUp:[]});
        reply({disposition:'queued'});
        line({type:'message_end',message:{role:'assistant',content:[{type:'text',text:'background continuation'}],stopReason:'stop'}});
        break;
      }
      const text = '<skill name="review" location="/review/SKILL.md">\nReview instructions\n</skill>\n\nguide';
      line({type:'queue_update',steering:[text],followUp:[]});
      reply({disposition:'queued'});
      line({type:'queue_update',steering:[],followUp:[]});
      line({type:'message_start',message:{role:'user',content:[{type:'text',text},...req.images]}});
      break;
    }
    case 'prompt': {
      if (req.message === '/'+config.wakeCommand) {
        reply({disposition:'handled'});
        break;
      }
      // Persist the native session header for a later content-free or direct reopen.
      if (!resumed && !writes.length) writeFileSync('history', JSON.stringify({
        type:'session',id:sessionId,cwd:process.cwd(),timestamp:new Date().toISOString()
      }));
      const write = {text:req.message,images:req.images?.length??0};
      if (attachments) {
        write.image_digests = (req.images ?? []).map(image => ({
          media_type:image.mimeType,
          sha256_digest:createHash('sha256').update(Buffer.from(image.data,'base64')).digest('hex')
        }));
        // A ready foreign peer must not overwrite the PID of the peer receiving prompts.
        writeFileSync('queue-writer.pid',String(process.pid));
      }
      if (manualCompaction) {
        // Observe fixture-authored stage data, not the driver's generated wording.
        write.workflow = readFileSync(join(dirname(extension),'guidance'),'utf8').includes('STAGE-COMPACT-FIXTURE');
      }
      writes.push(write);
      writeFileSync('writes.json',JSON.stringify(writes));
      if (req.message === '/fixture') {
        reply({disposition:'handled'});
        break;
      }
      active = true;
      reply({disposition:'started'});
      if (req.message === 'cancel compaction' || req.message === 'finish compaction') {
        settle(req.message);
      } else if (req.message === 'inspect workflow results') {
        mcpStart('workflow_find')({runs:[]}, false);
        mcpStart('workflow_inspect')({error:'Run unavailable.'}, true);
        mcpStart('workflow_inspect', {}, 'subfleet', 'truncated')('{"run_id":"opaque","revision":23,', false);
        mcpStart('workflow_inspect', {}, 'subfleet', 'prose')('See the revision notes.', false);
        settle();
      } else if (req.message === 'show subagent tools') {
        mcpStart('init')({orchestrator_token:'fixture-display-secret',subagents:[{name:'worker'}],workflows:[]}, false);
        mcpStart('subagent_list',{orchestrator_token:'fixture-display-secret'})({subagents:[{name:'worker'}]}, false);
        mcpStart('subagent_status',{orchestrator_token:'fixture-display-secret'})({sessions:[]}, false);
        mcpStart('subagent_stop',{session_id:'sf-1'})({outcome:'stopped'}, false);
        mcpStart('subagent_start',{subagent:'worker',description:'failed invocation'})({error:'Cannot start worker.'}, true);
        settle();
      } else if (req.message === 'park steering reply') {
        steeringEvidence = true;
        await parkSteeringReply();
      } else if (steeringEvidence) {
        settle();
      } else if (req.message === 'launch background commands') {
        backgroundCommands();
      } else if (req.message === 'correlate workflow tools') {
        correlateTools();
      } else if (manualCompaction && req.message !== 'hold reply' || attachments && req.message === 'edited' ||
          writes.length > 1 && writes[0].text?.startsWith('/skill:')) {
        settle();
      }
      break;
    }
    case 'clear_queue': reply({steering:[],followUp:[]}); break;
    case 'abort': line({type:'agent_settled',aborted:true}); reply(); break;
    default: throw Error(req.type);
  }
}
gate.close();
bridge.stdin.end();
