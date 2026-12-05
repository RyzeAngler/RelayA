import assert from 'node:assert/strict';
import http from 'node:http';
import {mkdtemp, mkdir, readFile, writeFile, rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import {spawn, execFileSync} from 'node:child_process';
import {once} from 'node:events';
import {setTimeout as delay} from 'node:timers/promises';
import {createRequire} from 'node:module';
const require = createRequire(join(process.cwd(),'src/frontend/package.json'));
const WS = require('ws');
const root = await mkdtemp(join(tmpdir(),'suxuan-v31-'));
const home = join(root,'home'), project = join(root,'not-a-repo'), config = join(home,'config.toml');
await mkdir(home); await mkdir(project);
const codex = execFileSync('which',['codex'],{encoding:'utf8'}).trim();
const marker='SUXUAN_LOCAL_SMOKE_OK';
let modelRequests=0;
const endpoint = http.createServer(async (req,res)=>{
  const chunks=[]; for await (const chunk of req) chunks.push(chunk);
  if (!req.url.startsWith('/v1/responses')) {res.writeHead(404).end('{}'); return;}
  modelRequests++;
  const request=JSON.parse(Buffer.concat(chunks));
  const message={id:'msg_local',type:'message',role:'assistant',status:'completed',content:[{type:'output_text',text:marker,annotations:[]}]};
  const response={id:'resp_local',object:'response',created_at:1,status:'completed',output:[message],model:request.model,usage:{input_tokens:1,output_tokens:1,total_tokens:2}};
  res.writeHead(200,{'Content-Type':'text/event-stream'});
  for (const event of [{type:'response.created',response:{...response,status:'in_progress',output:[]}},{type:'response.output_item.added',output_index:0,item:{...message,status:'in_progress',content:[]}},{type:'response.output_text.delta',output_index:0,content_index:0,item_id:message.id,delta:marker},{type:'response.output_item.done',output_index:0,item:message},{type:'response.completed',response}]) res.write(`event: ${event.type}\ndata: ${JSON.stringify(event)}\n\n`);
  res.end();
}).listen(0,'127.0.0.1');
await once(endpoint,'listening');
const portProbe = http.createServer().listen(0,'127.0.0.1');
await once(portProbe,'listening');
const port=portProbe.address().port;
await new Promise(r=>portProbe.close(r));
const origin='http://127.0.0.1:5173', base=`http://127.0.0.1:${port}/api/studio/v1`;
const initial=`# preserve this comment\nmodel = "gpt-5.4"\nmodel_provider = "local_smoke"\ncheck_for_update_on_startup = false\n\n[model_providers.local_smoke]\nname = "loopback only"\nbase_url = "http://127.0.0.1:${endpoint.address().port}/v1"\nenv_key = "SUXUAN_TEST_MODEL_KEY"\nwire_api = "responses"\nrequest_max_retries = 0\nstream_max_retries = 0\n\n[analytics]\nenabled = false\n`;
await writeFile(config,initial);
const app=spawn(resolve(process.argv[2] ?? './bin/suxuan-studio'),['-db',join(root,'studio.db'),'-ipc',join(root,'studio.sock'),'-http',`127.0.0.1:${port}`,'-allowed-origin',origin],{env:{HOME:home,CODEX_HOME:home,TERM:'xterm-256color',PATH:process.env.PATH,SUXUAN_ADAPTER_CODEX_PATH:codex,SUXUAN_STUDIO_API_TOKEN:'smoke-token',SUXUAN_TEST_MODEL_KEY:'fake-loopback-key'}});
let logs='';app.stderr.on('data',d=>logs+=d);
async function request(path, method='GET', body, status=200){
  const res=await fetch(base+path,{method,headers:{Authorization:'Bearer smoke-token','Content-Type':'application/json',Origin:origin},body:body===undefined?undefined:JSON.stringify(body)});
  const envelope=await res.json();
  assert.equal(res.status,status,JSON.stringify(envelope));return envelope.data;
}
async function until(fn,attempts=80){let value;for(let i=0;i<attempts;i++){value=await fn();if(value)return value;await delay(150);}throw Error('condition timed out');}
try {
  await until(()=>request('/health').catch(()=>null));
  const p=await request('/projects','POST',{name:'Non-Git smoke',root_path:project},201);
  assert.equal(p.is_git_repo,false); assert.deepEqual(await request(`/projects/${p.id}/diff`),{is_git_repo:false,branch:'',diff:''});
  const room=await request(`/projects/${p.id}/rooms`,'POST',{title:'Native local smoke',agents:[{agent_type:'codex',display_name:'Codex'}]},201);
  assert.equal(room.project_sync.codex.status,'registered');
  const contents=await readFile(config,'utf8'); assert.ok(contents.startsWith(initial));
  assert.ok(contents.includes(`[projects."${p.root_path}"]\ntrust_level = "trusted"`));
  console.log('PASS: real Studio created non-Git project; exact empty diff and Codex config registration');
  const agents=()=>request(`/rooms/${room.id}/agents`).then(r=>r.agents);
  const agent=(await agents())[0];
  await request(`/rooms/${room.id}/runs`, 'POST', {delivery_mode:'chat', session_id:room.active_session_id, client_submission_id:'non-git-smoke', content_markdown:`@{${agent.id}:${agent.display_name}} Local loopback fixture. Do not run tools.`}, 200);
  const turn=await until(async()=>{const list=(await request(`/rooms/${room.id}/messages`)).messages;return list.find(m=>m.sender_kind==='agent'&&['failed','completed','cancelled'].includes(m.status));});
  assert.equal(turn.status,'completed',JSON.stringify(turn)); assert.match(turn.content_markdown,new RegExp(marker)); assert.ok(modelRequests>0);
  const bound=await until(async()=>{const a=(await agents())[0];return a.turn_status==='idle'&&a.provider_session_id&&a;});
  console.log(`PASS: real codex exec completed in non-Git cwd using only ${modelRequests} loopback model request(s)`);
  const terminal=await request(`/room-agents/${agent.id}/terminal`,'POST',{cols:120,rows:34},201);
  assert.equal(terminal.session_id,bound.provider_session_id);
  const socket=new WS(`ws://127.0.0.1:${port}${terminal.ws_path}`,{origin});
  let output=''; socket.on('message',(chunk,binary)=>{if(binary)output+=chunk;}); socket.on('error',e=>{logs+=String(e)});
  await until(()=>/OpenAI Codex|model:|esc to interrupt|shortcuts/i.test(output) && output.length>80).catch(e=>{console.error(JSON.stringify(output.slice(0,3500)));throw e;});
  assert.doesNotMatch(output,/trust this directory|do you trust/i); assert.equal((await agents())[0].turn_status,'idle');
  socket.close(); await delay(200); assert.equal((await agents())[0].turn_status,'idle');
  assert.equal(await readFile(config,'utf8'),contents);
  console.log('PASS: real codex resume PTY rendered without trust prompt; chat remained unblocked; config unchanged');
} catch(e){console.error(logs.replaceAll(root,'<temporary>'));throw e;} finally {
  app.kill('SIGTERM'); await once(app,'exit'); endpoint.close(); await rm(root,{recursive:true,force:true});
}
