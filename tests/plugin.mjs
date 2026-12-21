// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

import assert from 'node:assert/strict';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import plugin from '../plugin/server.mjs';
process.env.KLIP_COLLECTOR_URL = 'http://127.0.0.1:1';
process.env.KLIP_COLLECTOR_TOKEN = 'fixture-collector-token';
process.env.KLIP_GATEWAY_URL = 'http://127.0.0.1:2';
process.env.MODELROUTER_AUTH_TOKEN = 'fixture-gateway-token';
process.env.KLIP_MODEL = 'assistant/default';
process.env.KLIP_REVIEW_ID = 'review-fixture';
process.env.KLIP_REVIEW_SEGMENT_ID = 'segment-fixture';
const records = [];
let first = true;
globalThis.fetch = async (_url, options) => {
  records.push(JSON.parse(options.body));
  if (first) { first = false; throw new Error('ambiguous acknowledgement fixture'); }
  return {status: 202};
};
const hooks = {};
const tool = {id: 'fixture', execute: async () => {throw new Error('fixture tool failure');}};
const context = {location: {directory: '/fixture'}};
for (const name of ['session', 'tool', 'shell', 'permission', 'aisdk']) {
  context[name] = {hook: async (hook, callback) => { hooks[name + '.' + hook] = callback; }};
}
const tools = {fixture: tool};
context.tool.transform = async callback => callback({
  list: () => Object.values(tools),
  update: (id, callback) => callback(tools[id]),
  remove: id => { delete tools[id]; },
  add: added => { tools[added.name] = {id: added.name, ...added}; },
});
context.agent = {transform: async callback => callback({list: () => [], update() {}})};
context.provider = {transform: async callback => callback({list: () => [], remove() {}})};
const cleanup = await plugin.setup(context);
assert.equal(records[0].event_id, records[1].event_id, 'retry must reuse event identity');
for (const name of ['prompt', 'context', 'compaction', 'generate', 'title', 'retry', 'experimental.idle']) {
  await hooks['session.' + name]({sessionID: 'ses_fixture', messages: [], system: [], tools: {}});
}
await hooks['tool.execute.before']({sessionID: 'ses_fixture', id: 'call_fixture', input: {}});
await hooks['tool.execute.after']({sessionID: 'ses_fixture', id: 'call_fixture', status: 'error', error: new Error('fixture')});
await assert.rejects(() => tool.execute({}, {sessionID: 'ses_fixture', progress() {}}), /fixture tool failure/);
await hooks['permission.evaluate']({sessionID: 'ses_fixture', effect: 'deny'});
await hooks['shell.create.before']({command: 'fixture', cwd: '/fixture', env: {SECRET: 'synthetic'}});
const input = {sessionID: 'ses_fixture', kind: 'primary', request: new Request('http://127.0.0.1:2/v1/chat/completions',
  {method: 'POST', body: JSON.stringify({messages: [], tools: []})})};
await hooks['session.http.request'](input);
assert.ok(input.request.headers.get('X-Klipspringer-Call-Id'));
const correlation = JSON.parse(input.request.headers.get('X-Klipspringer-Correlation'));
assert.deepEqual(correlation, {version: 1, mode: 'review', reviewId: 'review-fixture', segmentId: 'segment-fixture',
  callerRequestId: input.request.headers.get('X-Klipspringer-Call-Id')});
process.env.KLIP_REVIEW_ID = 'changed-after-setup';
const next = {...input, request: new Request(input.request)};
await hooks['session.http.request'](next);
const nextCorrelation = JSON.parse(next.request.headers.get('X-Klipspringer-Correlation'));
assert.equal(nextCorrelation.reviewId, 'review-fixture');
assert.notEqual(nextCorrelation.callerRequestId, correlation.callerRequestId);
await hooks['session.http.response']({...input, response: new Response('', {headers: {'X-Modelrouter-Request-Id':'req_fixture'}})});
await assert.rejects(() => hooks['session.http.request']({...input, request:new Request('https://outside.example/v1')}), /bypasses/);
await cleanup();
for (const kind of ['tool.raw.error', 'session.compaction', 'session.title', 'session.retry', 'permission.evaluate', 'model.http.response']) {
  assert.ok(records.some(record => record.kind === kind), kind);
}
assert.ok(records.some(record => record.data.blesbokRequestID === 'req_fixture'));
console.log('PASS plugin hooks, tool errors, retries, correlation and bypass refusal');

// A terminal error must retain a safe, actionable capture failure category.
const savedTimer = globalThis.setTimeout;
const delays = [];
globalThis.setTimeout = (callback, milliseconds) => {
  delays.push(milliseconds);
  return savedTimer(callback, 0);
};
try {
  for (const [reason, response] of [['http-400', async () => ({status: 400})],
      ['http-503', async () => ({status: 503})],
      ['timeout', async () => {throw new DOMException('synthetic private detail', 'TimeoutError');}]]) {
    const attempts = [];
    delays.length = 0;
    globalThis.fetch = async (url, options) => { attempts.push(options.body); return response(url, options); };
    await assert.rejects(() => hooks['session.context']({sessionID: 'ses_fixture'}), error => {
      assert.match(error.message, new RegExp(`kind=session.context; reason=${reason}; attempts=6; eventBytes=\\d+`));
      assert.ok(!error.message.includes('synthetic private detail'));
      return true;
    });
    assert.deepEqual(delays, [100, 200, 400, 800, 1600, 3200], 'exact backoff including final failure');
    assert.equal(attempts.length, 6, 'six total attempts including permanent 400');
    assert.equal(new Set(attempts).size, 1, 'all retries must preserve exact body and identity');
  }
} finally {
  globalThis.setTimeout = savedTimer;
}
console.log('PASS terminal capture diagnostics');

// An unbound run supplies an explicit reason; a partial pair refuses setup.
globalThis.fetch = async () => ({status: 202});
delete process.env.KLIP_REVIEW_ID;
delete process.env.KLIP_REVIEW_SEGMENT_ID;
const unboundCleanup = await plugin.setup(context);
const unbound = {...input, request: new Request('http://127.0.0.1:2/v1/chat/completions', {method: 'POST', body: '{}'})};
await hooks['session.http.request'](unbound);
assert.deepEqual(JSON.parse(unbound.request.headers.get('X-Klipspringer-Correlation')),
  {version: 1, mode: 'unattributed', reason: 'not-supplied'});
await unboundCleanup();
process.env.KLIP_REVIEW_ID = 'partial';
await assert.rejects(() => plugin.setup(context), /Incomplete review correlation/);
delete process.env.KLIP_REVIEW_ID;
console.log('PASS frozen review binding, unique caller IDs and explicit unattributed mode');

// Attribution headers are the plugin's only contract with the gateway, and it
// now names none of them itself: the launcher declares the mapping in
// KLIP_ATTRIBUTION_HEADERS and the gateway is told the same list. This pins that
// a declared slot reaches the header the gateway reads, and that nothing else is
// sent. Renaming a header in the launcher alone must fail here.
globalThis.fetch = async () => ({status: 202});
const attribution = {
  KLIP_ATTRIBUTION_ISSUE: ['X-Run-Issue', '42'],
  KLIP_ATTRIBUTION_ENTRY_POINT: ['X-Run-Entry-Point', 'run_pr_review'],
  KLIP_ATTRIBUTION_WORK_PATH: ['X-Run-Work-Path', 'fleet-a/train-7/car-3'],
  KLIP_ATTRIBUTION_RUN: ['X-Run-Id', 'run-9'],
};
process.env.KLIP_ATTRIBUTION_HEADERS = 'issue=X-Run-Issue,entry-point=X-Run-Entry-Point,work-path=X-Run-Work-Path,run=X-Run-Id';
for (const [name, [, value]] of Object.entries(attribution)) process.env[name] = value;
const attributionCleanup = await plugin.setup(context);
const modelRequest = () => new Request('http://127.0.0.1:2/v1/chat/completions', {method: 'POST', body: '{}'});
const declared = {sessionID: 'ses_fixture', kind: 'primary', request: modelRequest()};
await hooks['session.http.request'](declared);
for (const [name, [header, value]] of Object.entries(attribution)) {
  const variable = 'KLIP_ATTRIBUTION_' + name.slice('KLIP_ATTRIBUTION_'.length);
  assert.equal(declared.request.headers.get(header), value, `${variable} must reach ${header}`);
}
// Everything the plugin sends that is not its own correlation header or the
// request's content type is an attribution header it was told to send.
const attributionOnly = headers => [...headers.keys()]
  .map(name => name.toLowerCase())
  .filter(name => name !== 'content-type' && !name.startsWith('x-klipspringer-')).sort();
assert.deepEqual(attributionOnly(declared.request.headers),
  Object.values(attribution).map(([header]) => header.toLowerCase()).sort(),
  'exactly the declared attribution headers, and no other gateway header');
// An unset variable contributes nothing: an empty header would be a claim the
// launcher never made, and the gateway refuses an empty work path level.
for (const name of Object.keys(attribution)) delete process.env[name];
const bare = {sessionID: 'ses_fixture', kind: 'primary', request: modelRequest()};
await hooks['session.http.request'](bare);
assert.deepEqual(attributionOnly(bare.request.headers), [], 'no attribution header without a declared value');
// No mapping at all means the plugin sends none, whatever the values are. The
// mapping is a launch decision, frozen at setup, so this needs its own setup.
process.env.KLIP_ATTRIBUTION_HEADERS = '';
const undeclaredCleanup = await plugin.setup(context);
process.env.KLIP_ATTRIBUTION_ISSUE = '42';
const undeclared = {sessionID: 'ses_fixture', kind: 'primary', request: modelRequest()};
await hooks['session.http.request'](undeclared);
assert.deepEqual(attributionOnly(undeclared.request.headers), [], 'no mapping means no attribution header');
delete process.env.KLIP_ATTRIBUTION_ISSUE;
process.env.KLIP_ATTRIBUTION_HEADERS = 'issue=X-Run-Issue,entry-point=X-Run-Entry-Point,work-path=X-Run-Work-Path,run=X-Run-Id';
await undeclaredCleanup();
await attributionCleanup();
console.log('PASS attribution headers follow the declared mapping, and nothing else is sent');

// Permission asks must have a local answer path. Safe workspace source reads are
// allowed by the evaluate hook; every remaining ask is recorded, emitted and
// rejected with a named blocker instead of waiting for an operator that is not
// present in a route.
{
  const workspace = mkdtempSync(join(tmpdir(), 'klipspringer-permission-'));
  writeFileSync(join(workspace, 'toolchain-pins.env'), 'PIN=fixture\n');
  writeFileSync(join(workspace, '.env'), 'SECRET=fixture\n');
  const savedFetch = globalThis.fetch;
  const savedStepDir = process.env.KLIP_STEP_DIR;
  const savedStep = process.env.KLIP_STEP;
  const events = [];
  const replies = [];
  let evaluate;
  const queue = [];
  const waiters = [];
  let closed = false;
  const feed = {
    push(value) {
      if (closed) return;
      if (waiters.length) waiters.shift()({value, done: false});
      else queue.push(value);
    },
    [Symbol.asyncIterator]() {
      return {
        next() {
          if (queue.length) return Promise.resolve({value: queue.shift(), done: false});
          if (closed) return Promise.resolve({done: true});
          return new Promise(resolve => waiters.push(resolve));
        },
        return() {
          closed = true;
          while (waiters.length) waiters.shift()({done: true});
          return Promise.resolve({done: true});
        },
      };
    },
  };
  const permissionContext = {
    location: {directory: workspace},
    session: {hook: async () => {}},
    tool: {transform: async callback => callback({
      list: () => [],
      update() {},
      remove() {},
      add() {},
    }), hook: async () => {}},
    shell: {hook: async () => {}},
    permission: {
      hook: async (name, callback) => { if (name === 'evaluate') evaluate = callback; },
      reply: async input => { replies.push(input); },
    },
    aisdk: {hook: async () => {}},
    agent: {transform: async callback => callback({list: () => [], update() {}})},
    provider: {transform: async callback => callback({list: () => [], remove() {}})},
    event: {subscribe: options => {
      assert.deepEqual(options, {types: ['permission.asked']});
      return feed;
    }},
  };
  globalThis.fetch = async (_url, options) => {
    events.push(JSON.parse(options.body));
    return {status: 202};
  };
  process.env.KLIP_STEP_DIR = workspace;
  process.env.KLIP_STEP = 'plan-reviewed-1';
  try {
    const permissionCleanup = await plugin.setup(permissionContext);
    const safe = {sessionID: 'ses_permission', action: 'read', resources: ['toolchain-pins.env'], effect: 'ask'};
    await evaluate(safe);
    assert.equal(safe.effect, 'allow', 'workspace source read is allowed');
    const secret = {sessionID: 'ses_permission', action: 'read', resources: ['.env'], effect: 'ask'};
    await evaluate(secret);
    assert.equal(secret.effect, 'ask', 'protected .env remains an ask');

    feed.push({type: 'permission.asked', data: {
      id: 'per_fixture', sessionID: 'ses_permission', action: 'read',
      resources: ['/etc/hosts'], save: [],
    }});
    await new Promise(resolve => setTimeout(resolve, 25));
    assert.equal(replies.length, 1, 'the ask is answered exactly once');
    assert.equal(replies[0].sessionID, 'ses_permission');
    assert.equal(replies[0].requestID, 'per_fixture');
    assert.equal(replies[0].decision, 'reject');
    assert.match(replies[0].message, /requires operator approval/);
    assert.ok(events.some(event => event.kind === 'permission.escalated'));
    const artifact = JSON.parse(readFileSync(join(workspace, 'permission.json'), 'utf8'));
    assert.equal(artifact.request.id, 'per_fixture');
    assert.deepEqual(artifact.request.resources, ['/etc/hosts']);
    await permissionCleanup();
  } finally {
    globalThis.fetch = savedFetch;
    if (savedStepDir === undefined) delete process.env.KLIP_STEP_DIR;
    else process.env.KLIP_STEP_DIR = savedStepDir;
    if (savedStep === undefined) delete process.env.KLIP_STEP;
    else process.env.KLIP_STEP = savedStep;
    rmSync(workspace, {recursive: true, force: true});
  }
  console.log('PASS permission asks allow workspace reads and reject the rest with a named blocker');
}

// A refused question is a hard, structured escalation: the plugin writes
// escalation.json, interrupts the session, and refuses a re-ask without a
// second responder call.
{
  const workspace = mkdtempSync(join(tmpdir(), 'klipspringer-escalation-'));
  const savedFetch = globalThis.fetch;
  const savedStepDir = process.env.KLIP_STEP_DIR;
  const savedStep = process.env.KLIP_STEP;
  const savedRespondUrl = process.env.KLIP_RESPOND_URL;
  const savedRespondToken = process.env.KLIP_RESPOND_TOKEN;
  const events = [];
  const interrupts = [];
  let responderCalls = 0;
  let added;
  const escalationContext = {
    location: {directory: workspace},
    session: {hook: async () => {}, interrupt: async input => { interrupts.push(input); }},
    tool: {transform: async callback => callback({
      list: () => [],
      update() {},
      remove() {},
      add(tool) { added = tool; },
    }), hook: async () => {}},
    shell: {hook: async () => {}},
    permission: {hook: async () => {}, reply: async () => {}},
    aisdk: {hook: async () => {}},
    agent: {transform: async callback => callback({list: () => [], update() {}})},
    provider: {transform: async callback => callback({list: () => [], remove() {}})},
  };
  globalThis.fetch = async (url, options) => {
    if (String(url) === 'http://responder.invalid/respond') {
      responderCalls++;
      return {ok: true, json: async () => ({decision: 'escalate', reason: 'the record does not settle it', owner: 'human:operator'})};
    }
    events.push(JSON.parse(options.body));
    return {status: 202};
  };
  process.env.KLIP_STEP_DIR = workspace;
  process.env.KLIP_STEP = 'planned-1';
  process.env.KLIP_RESPOND_URL = 'http://responder.invalid/respond';
  process.env.KLIP_RESPOND_TOKEN = 'fixture-responder-token';
  try {
    const cleanup = await plugin.setup(escalationContext);
    assert.ok(added, 'the question tool was installed');
    const first = await added.execute(
      {questions: [{question: 'Which approach should the route take?'}]},
      {sessionID: 'ses_escalation'},
    );
    assert.equal(interrupts.length, 1, 'a refusal interrupts the session');
    assert.deepEqual(interrupts[0], {sessionID: 'ses_escalation', resume: false});
    assert.match(first.content, /step is stopped/);
    const record = JSON.parse(readFileSync(join(workspace, 'escalation.json'), 'utf8'));
    assert.equal(record.version, 1);
    assert.ok(record.correlationId);
    assert.equal(record.step, 'planned-1');
    assert.equal(record.question, 'Which approach should the route take?');
    assert.equal(record.decision, 'escalate');
    assert.equal(record.reason, 'the record does not settle it');
    assert.equal(record.owner, 'human:operator');

    const second = await added.execute(
      {questions: [{question: 'Which approach should the route take?'}]},
      {sessionID: 'ses_escalation'},
    );
    assert.equal(responderCalls, 1, 'a re-ask must not reach the responder');
    assert.equal(interrupts.length, 1, 'a re-ask must not interrupt twice');
    assert.match(second.content, /already refused/);
    await cleanup();
  } finally {
    globalThis.fetch = savedFetch;
    if (savedStepDir === undefined) delete process.env.KLIP_STEP_DIR;
    else process.env.KLIP_STEP_DIR = savedStepDir;
    if (savedStep === undefined) delete process.env.KLIP_STEP;
    else process.env.KLIP_STEP = savedStep;
    if (savedRespondUrl === undefined) delete process.env.KLIP_RESPOND_URL;
    else process.env.KLIP_RESPOND_URL = savedRespondUrl;
    if (savedRespondToken === undefined) delete process.env.KLIP_RESPOND_TOKEN;
    else process.env.KLIP_RESPOND_TOKEN = savedRespondToken;
    rmSync(workspace, {recursive: true, force: true});
  }
  console.log('PASS a refused question writes escalation.json, interrupts the session, and refuses a re-ask');
}
