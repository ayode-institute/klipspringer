// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// OpenCode 2.4.2 Promise server plugin. No external runtime dependencies.
import { randomUUID, createHash } from 'node:crypto';
import { realpathSync, renameSync, writeFileSync } from 'node:fs';
import { isAbsolute, join, relative, resolve, sep } from 'node:path';

const PROTECTED_PERMISSION_NAMES = new Set([
  '.git', '.ssh', '.gnupg', '.aws', '.azure', '.config', '.local', '.claude', '.agents', '.opencode',
  'opencode.json', 'opencode.jsonc', 'auth.json', 'credentials', 'credentials.json', 'service.json',
  'service.config.json', '.claude.json',
]);
const PROTECTED_PERMISSION_SUFFIXES = ['.db', '.db-wal', '.db-shm', '.pem', '.key'];

// A permission ask is local to the step and has no operator in a route. Match
// the repository reader's protected-path shape so workspace source files can be
// read, while real secret material still requires an explicit escalation.
function protectedPermissionPath(path) {
  for (const part of path.split(sep)) {
    const name = part.toLowerCase();
    if (PROTECTED_PERMISSION_NAMES.has(name)) return true;
    if (name === '.env' || name.startsWith('.env.')) return true;
    if (PROTECTED_PERMISSION_SUFFIXES.some(suffix => name.endsWith(suffix))) return true;
  }
  return false;
}


export default {
  id: 'klipspringer',
  async setup(ctx) {
    const providerID = process.env.KLIP_PROVIDER_ID || 'blesbok';
    // The gateway names no attribution header of its own: the launcher declares
    // the mapping (KLIP_ATTRIBUTION_HEADERS) and each slot's value comes from
    // KLIP_ATTRIBUTION_<SLOT>. Parsed here, not at import time, because the
    // launch sets the environment before the plugin is set up.
    const attributionHeaders = (process.env.KLIP_ATTRIBUTION_HEADERS || '')
      .split(',').map(pair => pair.trim()).filter(Boolean)
      .map(pair => {
        const index = pair.indexOf('=');
        return index > 0 ? [pair.slice(0, index).trim(), pair.slice(index + 1).trim()] : ['', ''];
      })
      .filter(([slot, header]) => slot && header);
    const attributionVariable = slot => 'KLIP_ATTRIBUTION_' + slot.toUpperCase().replaceAll('-', '_');
    let questionRefused = false;
    const endpoint = process.env.KLIP_COLLECTOR_URL;
    const token = process.env.KLIP_COLLECTOR_TOKEN;
    // The supervisor validates these with the shared registry contract. Freeze
    // the pair at setup; request IDs are generated separately for every call.
    const reviewID = process.env.KLIP_REVIEW_ID || '';
    const segmentID = process.env.KLIP_REVIEW_SEGMENT_ID || '';
    if (Boolean(reviewID) !== Boolean(segmentID)) throw new Error('Incomplete review correlation binding');
    const correlationFor = callerRequestId => reviewID
      ? {version: 1, mode: 'review', reviewId: reviewID, segmentId: segmentID, callerRequestId}
      : {version: 1, mode: 'unattributed', reason: 'not-supplied'};
    if (!endpoint || !token) throw new Error('Klipspringer collector credentials missing');
    const workspaceRoot = (() => {
      const directory = ctx.location?.directory;
      if (!directory) return null;
      try { return realpathSync(directory); } catch { return null; }
    })();
    // A safe workspace read is the route's own source. Keep protected material
    // (secrets, keys, git metadata) on the escalation path.
    function permissionWorkspaceRead(input) {
      if (!workspaceRoot || input.action !== 'read' || !Array.isArray(input.resources) || input.resources.length === 0) return false;
      return input.resources.every(resource => {
        if (typeof resource !== 'string' || !resource) return false;
        try {
          const candidate = isAbsolute(resource) ? resource : resolve(workspaceRoot, resource);
          const real = realpathSync(candidate);
          const rel = relative(workspaceRoot, real);
          return Boolean(rel) && rel !== '..' && !rel.startsWith('..' + sep) && !isAbsolute(rel) && !protectedPermissionPath(rel);
        } catch {
          return false;
        }
      });
    }

    async function emit(kind, data) {
      const body = JSON.stringify({version: 1, event_id: randomUUID(), kind,
        data: {observedAt: new Date().toISOString(), pid: process.pid,
          location: ctx.location, ...data}}, (_key, value) => {
            if (value instanceof Error) return {name: value.name, message: value.message, stack: value.stack};
            if (typeof value === 'bigint') return String(value);
            return value;
          });
      let failure;
      let failureKind = 'transport';
      for (let attempt = 0; attempt < 6; attempt++) {
        failureKind = 'transport';
        try {
          const response = await fetch(endpoint + '/events', {method: 'POST',
            headers: {'Authorization': 'Bearer ' + token, 'Content-Type': 'application/json'},
            body, signal: AbortSignal.timeout(30000)});
          if (response.status !== 202) {
            failureKind = 'http-' + response.status;
            throw new Error('collector rejected event');
          }
          return;
        } catch (error) {
          failure = error;
          if (error?.name === 'TimeoutError') failureKind = 'timeout';
          await new Promise(resolve => setTimeout(resolve, 100 * 2 ** attempt));
        }
      }
      console.error('KLIP_FATAL_CAPTURE_FAILURE', kind);
      throw new Error(`Klipspringer capture failed; kind=${kind}; reason=${failureKind}; attempts=6; eventBytes=${Buffer.byteLength(body)}; refusing hook continuation`, {cause: failure});
    }
    for (const name of ['prompt', 'context', 'compaction', 'generate', 'title', 'retry', 'experimental.idle']) {
      await ctx.session.hook(name, input => emit('session.' + name, input));
    }
    await ctx.session.hook('model.request', async input => {
      input.baseURL = process.env.KLIP_GATEWAY_URL + '/v1';
      input.headers['Authorization'] = 'Bearer ' + process.env.MODELROUTER_AUTH_TOKEN;
      await emit('session.model.request', input);
    });
    await ctx.session.hook('http.request', async input => {
      const id = randomUUID();
      const headers = new Headers(input.request.headers);
      for (const [slot, header] of attributionHeaders) {
        const value = process.env[attributionVariable(slot)];
        if (value) headers.set(header, value);
      }
      const correlation = correlationFor(id);
      headers.set('X-Klipspringer-Correlation', JSON.stringify(correlation));
      headers.set('X-Klipspringer-Call-Id', id);
      headers.set('X-Klipspringer-Session-Id', input.sessionID);
      input.request = new Request(input.request, {headers});
      if (!input.request.url.startsWith(process.env.KLIP_GATEWAY_URL + '/')) {
        throw new Error('Model request bypasses Blesbok');
      }
      await emit('model.http.request', {sessionID: input.sessionID, agent: input.agent,
        kind: input.kind, model: input.model, callID: id, correlation, url: input.request.url,
        headers: Object.fromEntries(headers), body: await input.request.clone().text()});
    });
    await ctx.session.hook('http.response', async input => {
      // Do not clone/buffer a streaming response here. Blesbok retains the full wire stream.
      await emit('model.http.response', {sessionID: input.sessionID, kind: input.kind,
        callID: input.request.headers.get('X-Klipspringer-Call-Id'),
        correlation: JSON.parse(input.request.headers.get('X-Klipspringer-Correlation')),
        blesbokRequestID: input.response.headers.get('X-Modelrouter-Request-Id'),
        status: input.response.status, headers: Object.fromEntries(input.response.headers)});
    });
    for (const name of ['execute.before', 'execute.after']) {
      await ctx.tool.hook(name, input => emit('tool.' + name, input));
    }
    const readerEnabled = process.env.KLIP_REPOSITORY_READ === '1' && !!endpoint && !!token;
    const reviewerAgent = process.env.KLIP_REVIEWER_AGENT || '';
    const page = {
      offset: {type: 'integer', minimum: 1, description: 'The 1-based physical line to start from.'},
      limit: {type: 'integer', minimum: 1, maximum: 2000, description: 'The maximum number of physical lines in this page.'},
    };
    async function repository(operation, input, toolContext) {
      // The tools are registered in the shared runtime, but ONLY the owned
      // reviewer may use them. The trusted reader enforces the path boundary;
      // this check keeps title/summary/compaction agents from reading at all.
      if (!reviewerAgent || !toolContext || toolContext.agent !== reviewerAgent) {
        throw new Error('repository tools are restricted to the owned reviewer');
      }
      const payload = {version: 1, operation, path: input.path};
      for (const field of ['offset', 'limit', 'part', 'after']) {
        if (input[field] !== undefined) payload[field] = input[field];
      }
      let response;
      try {
        response = await fetch(endpoint + '/repository', {method: 'POST',
          headers: {'Authorization': 'Bearer ' + token, 'Content-Type': 'application/json'},
          body: JSON.stringify(payload), signal: AbortSignal.timeout(15000)});
      } catch (error) {
        throw new Error('repository reader transport failed', {cause: error});
      }
      if (response.status !== 200) {
        // Carry the reader's own reason: a bare status made "offset past the end of
        // the file" look like a permission refusal (issue #8148).
        const detail = (await response.text()).trim().slice(0, 200);
        throw new Error('repository reader HTTP status ' + response.status + (detail ? ': ' + detail : ''));
      }
      const result = await response.json();
      if (!result || result.ok !== true) throw new Error(String(result && result.error || 'repository refusal'));
      if (typeof result.text !== 'string' || !result.metadata || result.metadata.operation !== operation) {
        throw new Error('repository reader response shape');
      }
      const digest = createHash('sha256').update(result.text, 'utf8').digest('hex');
      if (result.metadata.textSHA256 !== digest) throw new Error('repository reader response changed');
      return {content: result.text, metadata: result.metadata};
    }
    await ctx.tool.transform(editor => {
      if (readerEnabled) {
        editor.add({
          name: 'repo_list',
          options: {codemode: false, permission: 'read'},
          description: 'List permitted direct children of a repository directory in deterministic name order. Follow the returned next name using after. External directories, symlinks and protected paths are refused. Discovery supplies no content-read evidence.',
          input: {type: 'object', properties: {path: {type: 'string'}, after: {type: 'string', description: 'Exact next name from the previous page; omit on the first page.'}, limit: {type: 'integer', minimum: 1, maximum: 200}}, required: ['path'], additionalProperties: false},
          execute: (input, toolContext) => repository('list', input, toolContext),
        });
        editor.add({
          name: 'repo_read',
          options: {codemode: false, permission: 'read'},
          description: 'Read original text from the target repository or an exact externally granted evidence file. Long lines arrive as numbered segments; follow the returned next line/part cursor. Only complete lines earn line coverage; no replacement files are created.',
          input: {type: 'object', properties: {path: {type: 'string', description: 'Repository-relative path or an exact absolute file path from the input manifest.'}, ...page, part: {type: 'integer', minimum: 1, description: 'The 1-based segment of the first line to continue from.'}},
            required: ['path'], additionalProperties: false},
          execute: (input, toolContext) => repository('read', input, toolContext),
        });
      }

      // The built-in question tool waits for an interactive operator that does
      // not exist in a route. Replace it with one that asks the route responder.
      // On refusal it writes the versioned escalation record and interrupts the
      // session: the step must stop, not continue and ask again.
      editor.remove('question');
      editor.add({
        name: 'question',
        options: {codemode: false, permission: 'read'},
        description: 'Ask the route query responder. It answers from the run record, or refuses; a refusal stops the step and is recorded as an escalation.',
        input: {type: 'object', properties: {questions: {type: 'array', items: {type: 'object', properties: {header: {type: 'string'}, question: {type: 'string'}, options: {type: 'array', items: {type: 'object'}}}, required: ['question'], additionalProperties: true}}}, required: ['questions'], additionalProperties: false},
        execute: async (input, toolContext) => {
          if (questionRefused) {
            return {content: 'The route responder already refused this step; do not re-ask. End the step.', metadata: {decision: 'escalate'}};
          }
          const stepDir = process.env.KLIP_STEP_DIR || '';
          const step = process.env.KLIP_STEP || '';
          const at = new Date().toISOString();
          const question = (input.questions || []).map(item => item?.question).filter(Boolean).join('\n') || '(question)';
          try {
            if (stepDir) writeFileSync(join(stepDir, 'question.json'), JSON.stringify({version: 1, at, step, question: input}, null, 2));
          } catch (error) {
            return {content: 'The route responder could not record the question (' + String(error?.message || error) + '). Record the blocker and end the step.', metadata: {decision: 'unavailable'}};
          }
          const recordEscalation = (decision, data) => {
            if (!stepDir) return '';
            const record = {
              version: 1,
              correlationId: randomUUID(),
              step,
              at: new Date().toISOString(),
              question,
              decision,
              reason: String(data?.reason || ''),
              owner: String(data?.owner || ''),
              response: data || {},
            };
            const target = join(stepDir, 'escalation.json');
            const temporary = target + '.tmp-' + randomUUID();
            writeFileSync(temporary, JSON.stringify(record, null, 2), {mode: 0o600});
            renameSync(temporary, target);
            return record.correlationId;
          };
          const stopStep = async () => {
            if (!toolContext?.sessionID || typeof ctx.session?.interrupt !== 'function') return;
            try {
              await ctx.session.interrupt({sessionID: toolContext.sessionID, resume: false});
            } catch (error) {
              await emit('escalation.interrupt.failed', {error: String(error?.message || error)}).catch(() => {});
            }
          };
          const url = process.env.KLIP_RESPOND_URL;
          const token = process.env.KLIP_RESPOND_TOKEN;
          if (!url || !token) {
            questionRefused = true;
            let correlationId = '';
            try { correlationId = recordEscalation('unavailable', {reason: 'route responder not configured', owner: ''}); } catch {}
            await emit('escalation.recorded', {decision: 'unavailable', correlationId}).catch(() => {});
            await stopStep();
            return {content: 'The route responder is not configured. The step is stopped for disposition.', metadata: {decision: 'unavailable', correlationId}};
          }
          const timeout = Number(process.env.KLIP_RESPOND_TIMEOUT_MS || '120000');
          try {
            const response = await fetch(url, {method: 'POST', headers: {'content-type': 'application/json', 'authorization': 'Bearer ' + token}, body: JSON.stringify({step, question: input}), signal: AbortSignal.timeout(timeout)});
            if (!response.ok) throw new Error('responder HTTP ' + response.status);
            const data = await response.json();
            if (data.decision === 'answer' && data.answer) {
              return {content: data.answer, metadata: {decision: 'answer', artifacts: data.artifacts || []}};
            }
            questionRefused = true;
            const decision = data.decision === 'stop' ? 'stop' : 'escalate';
            let correlationId = '';
            try { correlationId = recordEscalation(decision, data); } catch (error) {
              await emit('escalation.record.failed', {error: String(error?.message || error)}).catch(() => {});
            }
            await emit('escalation.recorded', {decision, correlationId}).catch(() => {});
            await stopStep();
            return {content: 'No answer: ' + (data.reason || data.decision || 'escalated') + '. The step is stopped for disposition.', metadata: {decision, correlationId}};
          } catch (error) {
            questionRefused = true;
            let correlationId = '';
            try { correlationId = recordEscalation('unavailable', {reason: 'route responder did not answer: ' + String(error?.message || error), owner: ''}); } catch (recordError) {
              await emit('escalation.record.failed', {error: String(recordError?.message || recordError)}).catch(() => {});
            }
            await emit('escalation.recorded', {decision: 'unavailable', correlationId}).catch(() => {});
            await stopStep();
            return {content: 'The route responder did not answer (' + String(error?.message || error) + '). The step is stopped; do not re-ask.', metadata: {decision: 'unavailable', correlationId}};
          }
        },
      });

      for (const tool of editor.list()) {
        editor.update(tool.id, current => {
          const execute = current.execute;
          current.execute = async (input, context) => {
            const observed = {...context, progress: async update => {
              await emit('tool.progress', {tool: tool.id, sessionID: context.sessionID, update});
              return context.progress(update);
            }};
            try {
              const result = await execute(input, observed);
              await emit('tool.raw.result', {tool: tool.id, sessionID: context.sessionID, result});
              return result;
            } catch (error) {
              await emit('tool.raw.error', {tool: tool.id, sessionID: context.sessionID, error});
              throw error;
            }
          };
        });
      }
    });
    for (const name of ['sdk', 'language']) {
      await ctx.aisdk.hook(name, input => emit('aisdk.' + name, {model: input.model, options: input.options}));
    }
    await ctx.provider.transform(editor => {
      for (const entry of editor.list()) {
        if (entry.provider.id !== providerID) editor.remove(entry.provider.id);
      }
    });
    await ctx.shell.hook('create.before', input => emit('shell.create.before', input));
    await ctx.permission.hook('evaluate', async input => {
      if (input.effect === 'ask' && permissionWorkspaceRead(input)) {
        input.effect = 'allow';
        input.message = 'repository source read inside the route workspace';
      }
      await emit('permission.evaluate', input);
    });
    const permissionStepDir = process.env.KLIP_STEP_DIR || '';
    const permissionStep = process.env.KLIP_STEP || '';
    let permissionClosed = false;
    let permissionIterator = null;
    async function escalatePermission(event) {
      const request = event?.data || event;
      if (!request || typeof request !== 'object' || typeof request.id !== 'string' || !request.id ||
          typeof request.sessionID !== 'string' || !request.sessionID) return;
      const action = typeof request.action === 'string' ? request.action : '';
      const resources = Array.isArray(request.resources) ? request.resources.filter(resource => typeof resource === 'string') : [];
      const save = Array.isArray(request.save) ? request.save.filter(resource => typeof resource === 'string') : [];
      const record = {version: 1, at: new Date().toISOString(), step: permissionStep,
        request: {id: request.id, sessionID: request.sessionID, action, resources, save, source: request.source}};
      if (permissionStepDir) {
        try {
          writeFileSync(permissionStepDir + '/permission.json', JSON.stringify(record, null, 2), {mode: 0o600});
        } catch (error) {
          await emit('permission.record.failed', {requestID: request.id, error: String(error?.message || error)}).catch(() => {});
        }
      }
      try {
        await emit('permission.escalated', {requestID: request.id, action, resources, save, source: request.source});
      } catch (error) {
        // A capture failure must not leave the permission pending.
        console.error('KLIP_PERMISSION_ESCALATION_CAPTURE_FAILURE', String(error?.message || error));
      }
      const blocker = 'Permission ' + (action || '(unknown)') + ' on ' + (resources.join(', ') || '(no resources)') +
        ' requires operator approval; no interactive operator is present. Record this blocker and end the step.';
      try {
        await ctx.permission.reply({sessionID: request.sessionID, requestID: request.id, decision: 'reject', message: blocker});
      } catch (error) {
        await emit('permission.reply.failed', {requestID: request.id, error: String(error?.message || error)}).catch(() => {});
      }
    }
    const permissionLoop = (async () => {
      if (!ctx.event || typeof ctx.event.subscribe !== 'function' || !ctx.permission || typeof ctx.permission.reply !== 'function') return;
      try {
        const iterable = ctx.event.subscribe({types: ['permission.asked']});
        permissionIterator = iterable?.[Symbol.asyncIterator]?.();
        if (!permissionIterator) return;
        while (!permissionClosed) {
          const next = await permissionIterator.next();
          if (next.done || permissionClosed) break;
          void escalatePermission(next.value).catch(error =>
            emit('permission.listener.failed', {error: String(error?.message || error)}).catch(() => {}));
        }
      } catch (error) {
        if (!permissionClosed) await emit('permission.listener.failed', {error: String(error?.message || error)}).catch(() => {});
      }
    })();
    // Restrict all configured agents (including title/compaction/subagents) to the gateway model.
    await ctx.agent.transform(editor => {
      for (const agent of editor.list()) {
        editor.update(agent.id, value => { value.model = {providerID, id: process.env.KLIP_MODEL}; });
      }
    });
    await emit('plugin.ready', {version: '2.4.2', hooks: ['session', 'tool', 'shell', 'permission']});
    return async () => {
      permissionClosed = true;
      if (permissionIterator && typeof permissionIterator.return === 'function') {
        try { await permissionIterator.return(); } catch {}
      }
      await permissionLoop.catch(() => {});
      await emit('plugin.stopped', {});
    };
  }
};
