// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { mkdtempSync, readFileSync, rmSync, unlinkSync, writeFileSync } from 'node:fs';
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

// A question with no arbiter callback is a hard escalation: the plugin writes
// question.json with one correlation, writes escalation.json with the same
// correlation, interrupts the session, and refuses a re-ask locally.
{
  const workspace = mkdtempSync(join(tmpdir(), 'klipspringer-escalation-'));
  const savedFetch = globalThis.fetch;
  const savedStepDir = process.env.KLIP_STEP_DIR;
  const savedStep = process.env.KLIP_STEP;
  const savedSocket = process.env.KLIP_HARTEBEEST_SOCKET;
  const savedToken = process.env.KLIP_HARTEBEEST_TOKEN;
  const events = [];
  const interrupts = [];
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
  globalThis.fetch = async (_url, options) => {
    events.push(JSON.parse(options.body));
    return {status: 202};
  };
  process.env.KLIP_STEP_DIR = workspace;
  process.env.KLIP_STEP = 'planned-1';
  delete process.env.KLIP_HARTEBEEST_SOCKET;
  delete process.env.KLIP_HARTEBEEST_TOKEN;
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
    const question = JSON.parse(readFileSync(join(workspace, 'question.json'), 'utf8'));
    const record = JSON.parse(readFileSync(join(workspace, 'escalation.json'), 'utf8'));
    assert.equal(question.correlationId, record.correlationId, 'the question and escalation share one correlation');
    assert.equal(record.version, 1);
    assert.ok(record.correlationId);
    assert.equal(record.step, 'planned-1');
    assert.equal(record.question, 'Which approach should the route take?');
    assert.equal(record.decision, 'escalate');
    assert.match(record.reason, /no arbiter is configured/);
    assert.equal(record.owner, 'human:operator');

    const second = await added.execute(
      {questions: [{question: 'Which approach should the route take?'}]},
      {sessionID: 'ses_escalation'},
    );
    assert.equal(interrupts.length, 1, 'a re-ask must not interrupt twice');
    assert.match(second.content, /already refused/);
    await cleanup();
  } finally {
    globalThis.fetch = savedFetch;
    if (savedStepDir === undefined) delete process.env.KLIP_STEP_DIR;
    else process.env.KLIP_STEP_DIR = savedStepDir;
    if (savedStep === undefined) delete process.env.KLIP_STEP;
    else process.env.KLIP_STEP = savedStep;
    if (savedSocket === undefined) delete process.env.KLIP_HARTEBEEST_SOCKET;
    else process.env.KLIP_HARTEBEEST_SOCKET = savedSocket;
    if (savedToken === undefined) delete process.env.KLIP_HARTEBEEST_TOKEN;
    else process.env.KLIP_HARTEBEEST_TOKEN = savedToken;
    rmSync(workspace, {recursive: true, force: true});
  }
  console.log('PASS a question without an arbiter writes one correlated escalation, interrupts, and refuses a re-ask');
}

// A question answered by Hartebeest's callback returns the arbiter answer and
// records the same correlation in question.json and query.response.json.
{
  const workspace = mkdtempSync(join(tmpdir(), 'klipspringer-arbiter-'));
  const savedFetch = globalThis.fetch;
  const savedStepDir = process.env.KLIP_STEP_DIR;
  const savedStep = process.env.KLIP_STEP;
  const savedSocket = process.env.KLIP_HARTEBEEST_SOCKET;
  const savedToken = process.env.KLIP_HARTEBEEST_TOKEN;
  const events = [];
  const interrupts = [];
  const requests = [];
  let added;
  const socketPath = join(workspace, 'hartebeest.sock');
  const server = createServer((request, response) => {
    let body = '';
    request.on('data', chunk => { body += chunk; });
    request.on('end', () => {
      requests.push({headers: request.headers, body: JSON.parse(body)});
      response.setHeader('content-type', 'application/json');
      response.end(JSON.stringify({decision: 'answer', answer: 'Use the narrow path.', artifacts: ['docs/readme.md']}));
    });
  });
  server.listen(socketPath);
  const context = {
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
  globalThis.fetch = async (_url, options) => {
    events.push(JSON.parse(options.body));
    return {status: 202};
  };
  process.env.KLIP_STEP_DIR = workspace;
  process.env.KLIP_STEP = 'planned-1';
  process.env.KLIP_HARTEBEEST_SOCKET = socketPath;
  process.env.KLIP_HARTEBEEST_TOKEN = 'fixture-callback-token';
  try {
    const cleanup = await plugin.setup(context);
    assert.ok(added, 'the question tool was installed');
    const answer = await added.execute(
      {questions: [{question: 'Which approach should the route take?'}]},
      {sessionID: 'ses_arbiter'},
    );
    assert.equal(interrupts.length, 0, 'an answer does not interrupt the session');
    assert.equal(answer.content, 'Use the narrow path.');
    assert.equal(answer.metadata.decision, 'answer');
    assert.deepEqual(answer.metadata.artifacts, ['docs/readme.md']);
    const question = JSON.parse(readFileSync(join(workspace, 'question.json'), 'utf8'));
    const recorded = JSON.parse(readFileSync(join(workspace, 'query.response.json'), 'utf8'));
    assert.equal(recorded.correlationId, question.correlationId);
    assert.equal(recorded.response.decision, 'answer');
    assert.equal(recorded.response.answer, 'Use the narrow path.');
    assert.equal(requests.length, 1);
    assert.equal(requests[0].headers.authorization, 'Bearer fixture-callback-token');
    assert.equal(requests[0].body.step, 'planned-1');
    assert.equal(requests[0].body.correlationId, question.correlationId);
    assert.equal(requests[0].body.question.questions[0].question, 'Which approach should the route take?');
    await cleanup();
  } finally {
    server.close();
    rmSync(socketPath, {force: true});
    globalThis.fetch = savedFetch;
    if (savedStepDir === undefined) delete process.env.KLIP_STEP_DIR;
    else process.env.KLIP_STEP_DIR = savedStepDir;
    if (savedStep === undefined) delete process.env.KLIP_STEP;
    else process.env.KLIP_STEP = savedStep;
    if (savedSocket === undefined) delete process.env.KLIP_HARTEBEEST_SOCKET;
    else process.env.KLIP_HARTEBEEST_SOCKET = savedSocket;
    if (savedToken === undefined) delete process.env.KLIP_HARTEBEEST_TOKEN;
    else process.env.KLIP_HARTEBEEST_TOKEN = savedToken;
    rmSync(workspace, {recursive: true, force: true});
  }
  console.log('PASS a Hartebeest callback answer is returned and recorded with the question correlation');
}

// A callback refusal writes the escalation with the question's correlation,
// interrupts, and refuses a re-ask without a second callback.
{
  const workspace = mkdtempSync(join(tmpdir(), 'klipspringer-arbiter-refusal-'));
  const savedFetch = globalThis.fetch;
  const savedStepDir = process.env.KLIP_STEP_DIR;
  const savedStep = process.env.KLIP_STEP;
  const savedSocket = process.env.KLIP_HARTEBEEST_SOCKET;
  const savedToken = process.env.KLIP_HARTEBEEST_TOKEN;
  const events = [];
  const interrupts = [];
  let calls = 0;
  let added;
  const socketPath = join(workspace, 'hartebeest.sock');
  const server = createServer((request, response) => {
    calls++;
    request.resume();
    request.on('end', () => {
      response.setHeader('content-type', 'application/json');
      response.end(JSON.stringify({decision: 'escalate', reason: 'the record does not settle it', owner: 'human:operator'}));
    });
  });
  server.listen(socketPath);
  const context = {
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
  globalThis.fetch = async (_url, options) => {
    events.push(JSON.parse(options.body));
    return {status: 202};
  };
  process.env.KLIP_STEP_DIR = workspace;
  process.env.KLIP_STEP = 'planned-1';
  process.env.KLIP_HARTEBEEST_SOCKET = socketPath;
  process.env.KLIP_HARTEBEEST_TOKEN = 'fixture-callback-token';
  try {
    const cleanup = await plugin.setup(context);
    assert.ok(added, 'the question tool was installed');
    const first = await added.execute(
      {questions: [{question: 'Which approach should the route take?'}]},
      {sessionID: 'ses_arbiter_refusal'},
    );
    assert.equal(interrupts.length, 1);
    assert.match(first.content, /step is stopped/);
    const question = JSON.parse(readFileSync(join(workspace, 'question.json'), 'utf8'));
    const record = JSON.parse(readFileSync(join(workspace, 'escalation.json'), 'utf8'));
    assert.equal(record.correlationId, question.correlationId);
    assert.equal(record.decision, 'escalate');
    assert.equal(record.reason, 'the record does not settle it');
    assert.equal(record.owner, 'human:operator');
    const second = await added.execute(
      {questions: [{question: 'Which approach should the route take?'}]},
      {sessionID: 'ses_arbiter_refusal'},
    );
    assert.equal(calls, 1, 'a re-ask must not reach Hartebeest');
    assert.equal(interrupts.length, 1, 'a re-ask must not interrupt twice');
    assert.match(second.content, /already refused/);
    await cleanup();
  } finally {
    server.close();
    rmSync(socketPath, {force: true});
    globalThis.fetch = savedFetch;
    if (savedStepDir === undefined) delete process.env.KLIP_STEP_DIR;
    else process.env.KLIP_STEP_DIR = savedStepDir;
    if (savedStep === undefined) delete process.env.KLIP_STEP;
    else process.env.KLIP_STEP = savedStep;
    if (savedSocket === undefined) delete process.env.KLIP_HARTEBEEST_SOCKET;
    else process.env.KLIP_HARTEBEEST_SOCKET = savedSocket;
    if (savedToken === undefined) delete process.env.KLIP_HARTEBEEST_TOKEN;
    else process.env.KLIP_HARTEBEEST_TOKEN = savedToken;
    rmSync(workspace, {recursive: true, force: true});
  }
  console.log('PASS a callback refusal writes the question correlation, interrupts, and refuses a re-ask');
}

// The arbiter is a read-only second reader with no question tool. Its listed
// evidence is readable; writes and protected material are denied.
{
  const workspace = mkdtempSync(join(tmpdir(), 'klipspringer-arbiter-mode-'));
  const evidence = join(workspace, 'evidence');
  writeFileSync(join(workspace, 'log.txt'), 'step log\n');
  writeFileSync(join(workspace, '.env'), 'SECRET=1\n');
  const saved = {
    arbiter: process.env.KLIP_ARBITER,
    paths: process.env.KLIP_ARBITER_READ_PATHS,
    disabled: process.env.KLIP_QUESTION_DISABLED,
  };
  const savedFetch = globalThis.fetch;
  const hooks = {};
  let added;
  const context = {
    location: {directory: workspace},
    session: {hook: async () => {}},
    tool: {transform: async callback => callback({
      list: () => [],
      update() {},
      remove() {},
      add(tool) { added = tool; },
    }), hook: async () => {}},
    shell: {hook: async (name, callback) => { hooks['shell.' + name] = callback; }},
    permission: {hook: async (name, callback) => { hooks['permission.' + name] = callback; }, reply: async () => {}},
    aisdk: {hook: async () => {}},
    agent: {transform: async callback => callback({list: () => [], update() {}})},
    provider: {transform: async callback => callback({list: () => [], remove() {}})},
  };
  globalThis.fetch = async (_url, options) => {
    records.push(JSON.parse(options.body));
    return {status: 202};
  };
  process.env.KLIP_ARBITER = '1';
  process.env.KLIP_ARBITER_READ_PATHS = JSON.stringify([evidence, workspace]);
  process.env.KLIP_QUESTION_DISABLED = '1';
  try {
    const cleanup = await plugin.setup(context);
    assert.equal(added, undefined, 'the arbiter must not have a question tool');
    const read = {action: 'read', effect: 'ask', resources: [join(workspace, 'log.txt')]};
    await hooks['permission.evaluate'](read);
    assert.equal(read.effect, 'allow', 'a listed evidence read is allowed');
    const secret = {action: 'read', effect: 'ask', resources: [join(workspace, '.env')]};
    await hooks['permission.evaluate'](secret);
    assert.equal(secret.effect, 'deny', 'protected material stays denied');
    const write = {action: 'edit', effect: 'allow', resources: [join(workspace, 'log.txt')]};
    await hooks['permission.evaluate'](write);
    assert.equal(write.effect, 'deny', 'the arbiter cannot edit');
    await assert.rejects(() => hooks['shell.create.before']({command: 'true'}), /read-only/);
    await cleanup();
  } finally {
    globalThis.fetch = savedFetch;
    for (const [key, value] of Object.entries(saved)) {
      const name = key === 'arbiter' ? 'KLIP_ARBITER' : key === 'paths' ? 'KLIP_ARBITER_READ_PATHS' : 'KLIP_QUESTION_DISABLED';
      if (value === undefined) delete process.env[name];
      else process.env[name] = value;
    }
    rmSync(workspace, {recursive: true, force: true});
  }
  console.log('PASS the arbiter has no question tool, reads listed evidence, and cannot write or run shell');
}


// A pause gate holds the next model request, tool execution and shell creation
// without freezing the process; removing the marker lets the same hook continue.
async function runPauseGateCase() {
  const workspace = mkdtempSync(join(tmpdir(), 'klipspringer-pause-'));
  const gate = join(workspace, 'pause');
  const savedPause = process.env.KLIP_PAUSE_FILE;
  const savedFetch = globalThis.fetch;
  const pauseHooks = {};
  const pauseContext = {
    location: {directory: workspace},
    session: {hook: async (name, callback) => { pauseHooks['session.' + name] = callback; }, interrupt: async () => {}},
    tool: {
      hook: async (name, callback) => { pauseHooks['tool.' + name] = callback; },
      transform: async callback => callback({list: () => [], update() {}, remove() {}, add() {}}),
    },
    shell: {hook: async (name, callback) => { pauseHooks['shell.' + name] = callback; }},
    permission: {hook: async () => {}, reply: async () => {}},
    aisdk: {hook: async () => {}},
    agent: {transform: async callback => callback({list: () => [], update() {}})},
    provider: {transform: async callback => callback({list: () => [], remove() {}})},
  };
  process.env.KLIP_PAUSE_FILE = gate;
  globalThis.fetch = async () => ({status: 202});
  try {
    const cleanup = await plugin.setup(pauseContext);
    const check = async (name, call) => {
      writeFileSync(gate, 'paused\n');
      let resolved = false;
      const pending = Promise.resolve(call()).then(() => { resolved = true; });
      await new Promise(resolve => setTimeout(resolve, 200));
      assert.equal(resolved, false, name + ' must wait while paused');
      unlinkSync(gate);
      await pending;
      assert.equal(resolved, true, name + ' must continue after resume');
    };
    await check('model request', () => pauseHooks['session.model.request']({sessionID: 'ses_pause', headers: {}}));
    await check('tool execution', () => pauseHooks['tool.execute.before']({sessionID: 'ses_pause', id: 'call_pause', input: {}}));
    await check('shell creation', () => pauseHooks['shell.create.before']({command: 'true'}));
    await cleanup();
  } finally {
    globalThis.fetch = savedFetch;
    if (savedPause === undefined) delete process.env.KLIP_PAUSE_FILE;
    else process.env.KLIP_PAUSE_FILE = savedPause;
    rmSync(workspace, {recursive: true, force: true});
  }
  console.log('PASS pause gate holds model, tool and shell boundaries until resume');
}
await runPauseGateCase();

// The operator's optional server-limits shell policy is resolved by the launcher
// and injected as runtime-owned JSON. Direct invocations of blocked programs are
// denied before execution, while arguments, quoted mentions and search patterns
// stay allowed; telemetry still records the denied permission evaluation.
{
  const savedFetch = globalThis.fetch;
  const savedPolicy = process.env.KLIP_SHELL_POLICY;
  const events = [];
  globalThis.fetch = async (_url, options) => {
    events.push(JSON.parse(options.body));
    return {status: 202};
  };
  const makeContext = hooks => ({
    location: {directory: '/fixture'},
    session: {hook: async (name, callback) => { hooks['session.' + name] = callback; }},
    tool: {
      hook: async (name, callback) => { hooks['tool.' + name] = callback; },
      transform: async callback => callback({list: () => [], update() {}, remove() {}, add() {}}),
    },
    shell: {hook: async (name, callback) => { hooks['shell.' + name] = callback; }},
    permission: {
      hook: async (name, callback) => { hooks['permission.' + name] = callback; },
      reply: async () => {},
    },
    aisdk: {hook: async () => {}},
    agent: {transform: async callback => callback({list: () => [], update() {}})},
    provider: {transform: async callback => callback({list: () => [], remove() {}})},
  });
  try {
    const policy = {
      version: 1,
      blockedPrograms: ['go', 'govulncheck'],
      message: 'Direct Go toolchain commands are blocked; use ops-console MCP run_go_check so checks share the build:global build slot.',
    };
    process.env.KLIP_SHELL_POLICY = JSON.stringify(policy);
    const hooks = {};
    const cleanup = await plugin.setup(makeContext(hooks));
    const evaluate = hooks['permission.evaluate'];
    const createShell = hooks['shell.create.before'];
    const denyCases = [
      'go build ./...',
      'go test ./...',
      'go version',
      '/usr/local/go/bin/go build',
      './go.exe test',
      'govulncheck ./...',
      'FOO=bar go build',
      'FOO="a b" go build',
      'env FOO=bar go build',
      'env -i go test',
      'env -u PATH go build',
      'env -i FOO=bar go build',
      'env -- go build',
      'command go build',
      'command -p go build',
      'exec go build',
      'exec -a coder go build',
      'nohup go build',
      'nice -n 10 go build',
      'nice -10 go build',
      'nice --adjustment=5 go build',
      'ionice -c 3 go build',
      'ionice -c3 -n7 go build',
      'timeout 30s go build',
      'timeout -s KILL 30s go build',
      'timeout --preserve-status 1m go build',
      'xargs -n 1 go build',
      'xargs -I{} go build {}',
      'xargs --arg-file=list -- go test',
      'echo hi | go build',
      'echo hi; go build',
      'true && go test ./...',
      'false || go build',
      'echo a\ngo build',
      'go build &',
      '2>/dev/null go build',
      'go build 2>&1 | tee log',
      'echo $(go build ./...)',
      'out=$(go version)',
      'echo "$(go list ./...)"',
      'echo `go test ./...`',
      'echo "`go build`"',
      'echo hi | sh -c "go build"',
      "sh -c 'go build'",
      'bash -lc "go test ./..."',
      'zsh -c "env go build"',
      'dash -c "go version"',
      "eval 'go build'",
      'eval go build',
      "env nice -n 5 timeout 10s sh -c 'go build'",
    ];
    for (const command of denyCases) {
      const input = {sessionID: 'ses_policy', action: 'shell', resources: [command], effect: 'ask'};
      await evaluate(input);
      assert.equal(input.effect, 'deny', 'must deny: ' + command);
      assert.equal(input.message, policy.message, 'configured alternative for: ' + command);
      assert.ok(events.some(event => event.kind === 'permission.evaluate' && event.data.effect === 'deny' &&
        Array.isArray(event.data.resources) && event.data.resources[0] === command),
        'denied permission telemetry for: ' + command);
    }
    const allowCases = [
      "rg 'go build' docs",
      'rg "go build" docs',
      'echo "go test"',
      'git commit -m "fix go build"',
      'grep -n govulncheck file',
      'cat go.mod',
      'echo go build',
      'command -v go',
      'command -V go',
      'command -pv go',
      'command -p -v go',
      'nice -n 10 cat go.mod',
      'timeout 5s rg go build docs',
      'xargs -n 1 echo go build',
      'ionice -c 3 echo go build',
      'env -i echo go build',
      'sh -c "echo go build"',
      "bash -c \"printf 'go build'\"",
      'eval "echo go build"',
      "echo '$(go build)'",
      'echo "\\$(go build)"',
      'echo $(echo go build)',
      'echo "$(echo go build)"',
      'echo hi && echo go build',
      '2>/dev/null echo go build',
      'cat <<< "go build"',
      'ls /usr/local/go/bin/go',
      'go-land build',
      'GO version',
    ];
    for (const command of allowCases) {
      const input = {sessionID: 'ses_policy', action: 'shell', resources: [command], effect: 'ask'};
      await evaluate(input);
      assert.equal(input.effect, 'ask', 'must allow: ' + command);
    }
    const initiallyAllowed = {sessionID: 'ses_policy', action: 'shell', resources: ['go test ./...'], effect: 'allow'};
    await evaluate(initiallyAllowed);
    assert.equal(initiallyAllowed.effect, 'deny', 'policy deny overrides an allow rule');
    await assert.rejects(() => createShell({command: 'go build ./...', cwd: '/fixture', env: {}}),
      error => error.message === policy.message);
    await createShell({command: 'echo "go test"', cwd: '/fixture', env: {}});
    await cleanup();

    // An empty configured message falls back to a generic actionable refusal.
    process.env.KLIP_SHELL_POLICY = JSON.stringify({version: 1, blockedPrograms: ['go'], message: ''});
    const fallbackHooks = {};
    const fallbackCleanup = await plugin.setup(makeContext(fallbackHooks));
    const fallback = {sessionID: 'ses_policy', action: 'shell', resources: ['go build'], effect: 'ask'};
    await fallbackHooks['permission.evaluate'](fallback);
    assert.equal(fallback.effect, 'deny');
    assert.match(fallback.message, /blocked shell program "go"/i);
    assert.match(fallback.message, /sanctioned alternative/i);
    await fallbackCleanup();

    // No policy env means no blocked programs.
    delete process.env.KLIP_SHELL_POLICY;
    const emptyHooks = {};
    const emptyCleanup = await plugin.setup(makeContext(emptyHooks));
    const unblocked = {sessionID: 'ses_policy', action: 'shell', resources: ['go build'], effect: 'ask'};
    await emptyHooks['permission.evaluate'](unblocked);
    assert.equal(unblocked.effect, 'ask');
    await emptyHooks['shell.create.before']({command: 'go build', cwd: '/fixture', env: {}});
    await emptyCleanup();

    // A malformed runtime-injected policy refuses setup rather than weakening it.
    for (const malformed of [
      '{',
      JSON.stringify({version: 2, blockedPrograms: ['go']}),
      JSON.stringify({version: 1, blockedPrograms: 'go'}),
      JSON.stringify({version: 1, blockedPrograms: ['/usr/bin/go']}),
      JSON.stringify({version: 1, message: 42}),
    ]) {
      process.env.KLIP_SHELL_POLICY = malformed;
      await assert.rejects(() => plugin.setup(makeContext({})), /KLIP_SHELL_POLICY/);
    }
  } finally {
    globalThis.fetch = savedFetch;
    if (savedPolicy === undefined) delete process.env.KLIP_SHELL_POLICY;
    else process.env.KLIP_SHELL_POLICY = savedPolicy;
  }
  console.log('PASS shell policy parsing and command matcher deny direct blocked programs and allow mere mentions');
}
