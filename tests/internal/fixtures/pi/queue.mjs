#!/usr/bin/env node
// A managed RPC peer with separate raw and encoded budgets and a gated first reply.
import {spawn} from 'node:child_process';
import {existsSync, readFileSync, writeFileSync, watch} from 'node:fs';
import {createInterface} from 'node:readline';

if (process.argv.includes('--version')) {
  console.log('1.10.0');
  process.exit(0);
}
const extension = process.argv.find(arg => arg.endsWith('/subfleet.js'));
const config = JSON.parse(readFileSync(extension, 'utf8').split('\n')[0].slice('const config = '.length,-1));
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
const tools = (await call(2,'tools/list',{})).tools.map(t=>'mcp__subfleet__'+t.name);
const line = obj => console.log(JSON.stringify(obj));
line({type:'extension_ui_request',method:'notify',id:'ready',notifyType:'info',
  message:JSON.stringify({nonce:config.nonce,tools})});
const sessionId = process.argv[process.argv.indexOf('--session-id')+1];
const model = {provider:'local',id:'fixture',input:['text','image'],
  inputLimits:{images:{maxPerMessage:1},maxRequestBytes:350}};
const resumed = existsSync('history');
const writes = [];
let active = false;
let thinkingLevel = 'high';
function settle() {
  active = false;
  line({type:'message_end',message:{role:'assistant',content:[{type:'text',text:'done'}],stopReason:'stop'}});
  line({type:'agent_settled',aborted:false});
}
// Emit the managed MCP extension shape, followed by Pi's model-facing duplicate.
function mcpResult(tool, payload, isError) {
  const name = 'mcp__subfleet__' + tool;
  const content = [{type:'text',text:JSON.stringify(payload)}];
  const details = {server:'subfleet',tool};
  line({type:'tool_execution_start',toolCallId:tool,toolName:name,args:{}});
  line({type:'tool_execution_end',toolCallId:tool,toolName:name,
    result:{content,details,structuredContent:{content,structuredContent:payload,isError}}});
  line({type:'message_end',message:{role:'toolResult',toolCallId:tool,toolName:name,content,details,isError}});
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
    case 'get_state': reply({model,thinkingLevel,isStreaming:active,messageCount:resumed ? 2 : 0,sessionId,sessionFile:process.cwd()+'/history'}); break;
    case 'get_available_models': reply({models:[model]}); break;
    case 'get_available_thinking_levels': reply({levels:['high','low']}); break;
    case 'set_thinking_level': thinkingLevel = req.level; reply(); break;
    case 'get_commands': reply({commands:[
      {source:'extension',name:'fixture',description:'Run fixture'},
      {source:'prompt',name:'template'},
      ...(writes.at(-1)?.text!=='C'?[{source:'skill',name:'skill:review',description:'Review changes'}]:[])
    ]}); break;
    case 'steer': {
      const text = '<skill name="review" location="/review/SKILL.md">\nReview instructions\n</skill>\n\nguide';
      line({type:'queue_update',steering:[text],followUp:[]});
      reply({disposition:'queued'});
      line({type:'queue_update',steering:[],followUp:[]});
      line({type:'message_start',message:{role:'user',content:[{type:'text',text},...req.images]}});
      break;
    }
    case 'prompt':
      // Persist the native session header for a later content-free or direct reopen.
      if (!resumed && !writes.length) writeFileSync('history', JSON.stringify({
        type:'session',id:sessionId,cwd:process.cwd(),timestamp:new Date().toISOString()
      }));
      writes.push({text:req.message,images:req.images?.length??0});
      writeFileSync('writes.json',JSON.stringify(writes));
      active = true;
      reply({disposition:'started'});
      if (req.message === 'inspect workflow results') {
        mcpResult('workflow_find', {runs:[]}, false);
        mcpResult('workflow_inspect', {error:'Run unavailable.'}, true);
        settle();
      }
      if (writes.length > 1 && writes[0].text.startsWith('/skill:')) settle();
      break;
    case 'clear_queue': reply({steering:[],followUp:[]}); break;
    case 'abort': line({type:'agent_settled',aborted:true}); reply(); break;
    default: throw Error(req.type);
  }
}
gate.close();
bridge.stdin.end();
