#!/usr/bin/env node
'use strict';
const fs = require('node:fs');
const path = require('node:path');
const { randomUUID } = require('node:crypto');
const { spawn } = require('node:child_process');
const { once } = require('node:events');
const { setTimeout: pause } = require('node:timers/promises');
const local = name => path.join(__dirname, name);
const note = (name, value) => {
  const temp = local(`.note-${process.pid}`);
  fs.writeFileSync(temp, JSON.stringify(value));
  fs.renameSync(temp, local(name));
};
const capabilities = {studio_chat: true, native_tui: false, hub_task: false, project_register: true, list_models: true};
const keys = ['SUXUAN_STUDIO_API_TOKEN', 'SUXUAN_API_TOKEN', 'SUXUAN_DEV_API_TOKEN', 'VITE_SUXUAN_API_TOKEN', 'VITE_SUXUAN_STUDIO_API_TOKEN'];
async function emit(value) {
  if (!process.stdout.write(JSON.stringify(value) + '\n')) await once(process.stdout, 'drain');
}
async function hold(marker) {
  process.on('SIGTERM', () => {});
  process.on('SIGINT', () => {});
  note(marker, process.pid);
  for (const until = Date.now() + 90000; Date.now() < until; ) {
    if (fs.existsSync(local('teardown'))) return;
    await pause(100);
  }
}
async function main() {
  if (process.argv[2] === '--controlled-child') return hold('child.ready');
  const lines = fs.readFileSync(0, 'utf8').trimEnd().split('\n');
  if (lines.length !== 1) throw Error('expected one request followed by EOF');
  const input = JSON.parse(lines[0]);
  if (input.protocol !== 'suxuan.adapter.v1') throw Error('protocol mismatch');
  const { mode, version } = JSON.parse(fs.readFileSync(local('settings.json'), 'utf8'));
  const request = input.request || {};
  note(`observed-${input.op}.json`, {present: keys.filter(key => Object.hasOwn(process.env, key)), control: process.env.STEP03_CONTROL, resume: request.provider_session_id || '', cwd: input.working_dir || request.working_dir || ''});
  switch (input.op) {
    case 'probe':
      if (mode === 'slow-probe') return hold('probe.ready');
      if (mode === 'unsupported-executable' || mode === 'non-executable') {
        const executable = mode === 'unsupported-executable' ? process.execPath : local('settings.json');
        return emit({type: 'probe_result', available: false, executable, version, capabilities, diagnostic: 'unsupported CLI'});
      }
      if (mode === 'terminal-only') return emit({type: 'probe_result', available: true, executable: process.execPath, version, capabilities: {...capabilities, studio_chat: false, native_tui: true}, diagnostic: ''});
      return emit({type: 'probe_result', available: true, executable: process.execPath, version, capabilities, diagnostic: ''});
    case 'prepare_project':
      if (mode === 'bad-prepare') throw Error('controlled preparation failure');
      return emit({type: 'project_sync', status: 'registered', target: input.working_dir, diagnostic: ''});
    case 'list_models':
      if (mode === 'model-options') return emit({type: 'model_catalog', default_model: 'offline', models: [{id: 'offline', reasoning_efforts: ['careful'], supports_fast_mode: true}, {id: 'basic', reasoning_efforts: [], supports_fast_mode: false}], reasoning_efforts: ['balanced'], supports_fast_mode: true, custom_allowed: false, diagnostic: ''});
      return emit({type: 'model_catalog', default_model: 'offline', models: [{id: 'offline', display_name: 'Offline'}], reasoning_efforts: [], supports_fast_mode: false, custom_allowed: true, diagnostic: ''});
    case 'resolve_terminal':
      return emit({type: 'terminal_spec', executable: process.execPath, args: ['--version'], extra_env: {TERM: 'screen', PATH: '/not-a-trusted-path', DYLD_ADAPTER: 'blocked', SUXUAN_API_TOKEN: 'blocked'}});
    case 'run_turn': break;
    default: throw Error('unknown operation');
  }
  if (!request.room_agent_id || !request.working_dir || !request.prompt) throw Error('missing nested request fields');
  const session = mode === 'different-session' ? randomUUID() : request.provider_session_id || randomUUID();
  if (mode === 'no-session') return emit({type: 'completed'});
  await emit({type: 'session_started', provider_session_id: session});
  if (mode === 'tree') {
    spawn(process.execPath, [__filename, '--controlled-child'], {stdio: 'ignore', shell: false});
    return hold('parent.ready');
  }
  if (mode === 'gate') {
    note('turn.ready', process.pid);
    for (const until = Date.now() + 90000; !fs.existsSync(local('release')); ) {
      if (Date.now() >= until || fs.existsSync(local('teardown'))) throw Error('gate not released');
      await pause(50);
    }
  }
  if (mode === 'bad-frame') { process.stdout.write('not a JSON frame\n'); return; }
  if (mode === 'context') await emit({type: 'context_synced', name: 'fixture-only-receipt'});
  if (mode === 'explicit-failed') return emit({type: 'failed', error: 'controlled failure'});
  if (mode === 'explicit-cancelled') return emit({type: 'cancelled', error: 'controlled cancellation'});
  if (mode === 'nonzero') throw Error('controlled exit');
  if (mode === 'stderr') {
    fs.writeSync(2, 'DISCARD-PREFIX|' + 'd'.repeat(65536) + '|RETAIN-TAIL\n');
    process.exitCode = 2; return;
  }
  if (mode.startsWith('size-')) {
    const size = {'size-under':4194303,'size-exact':4194304,'size-over':4194305}[mode];
    const value = {type: 'text_delta', text: ''};
    value.text = 'd'.repeat(size - Buffer.byteLength(JSON.stringify(value)));
    await emit(value);
  } else await emit({type: 'text_delta', text: `generation=${version};resume=${request.provider_session_id || 'fresh'}`});
  await emit({type: 'tool_step', name: 'offline_check', capability_kind: 'tool'});
  await emit({type: 'raw_usage', usage_kind: 'single_request', raw_json: {input_tokens: 2, output_tokens: 1}});
  if (mode !== 'no-completed') await emit({type: 'completed', provider_session_id: session});
}
main().catch(error => { process.stderr.write(error.message + '\n'); process.exitCode = 1; });
