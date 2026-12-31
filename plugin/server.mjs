// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// OpenCode 2.7.0 Promise server plugin. No external runtime dependencies.
import { randomUUID, createHash } from 'node:crypto';
import { existsSync, realpathSync, renameSync, writeFileSync } from 'node:fs';
import { request as httpRequest } from 'node:http';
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

// postUnixJson posts one JSON request to Hartebeest's question callback socket.
// The socket is a filesystem path with a per-run bearer token; it is not a TCP
// endpoint and never leaves the host.
function postUnixJson(socketPath, path, token, payload, timeoutMs) {
  return new Promise((resolvePromise, rejectPromise) => {
    const body = JSON.stringify(payload);
    const request = httpRequest({
      socketPath, path, method: 'POST', timeout: timeoutMs,
      headers: {
        'content-type': 'application/json',
        'content-length': Buffer.byteLength(body),
        'authorization': 'Bearer ' + token,
      },
    }, response => {
      const chunks = [];
      response.on('data', chunk => chunks.push(chunk));
      response.on('end', () => {
        const text = Buffer.concat(chunks).toString('utf8');
        if (response.statusCode !== 200) {
          rejectPromise(new Error('Hartebeest callback HTTP ' + response.statusCode));
          return;
        }
        try {
          resolvePromise(JSON.parse(text));
        } catch {
          rejectPromise(new Error('Hartebeest callback returned invalid JSON'));
        }
      });
    });
    request.on('timeout', () => request.destroy(new Error('Hartebeest callback timed out')));
    request.on('error', rejectPromise);
    request.write(body);
    request.end();
  });
}


// Shell-command deny policy for the plugin's permission/shell hooks. The
// launcher resolves the operator's optional server-limits file and injects the
// policy after child-environment application, so this is runtime-owned input.
function shellPolicyFromEnvironment() {
  const raw = process.env.KLIP_SHELL_POLICY;
  if (raw === undefined || raw === '') return {blockedPrograms: [], message: ''};
  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch {
    throw new Error('Invalid KLIP_SHELL_POLICY JSON');
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw new Error('Invalid KLIP_SHELL_POLICY shape');
  }
  if (parsed.version !== undefined && parsed.version !== 1) {
    throw new Error('Unsupported KLIP_SHELL_POLICY version');
  }
  const section = parsed.shell && typeof parsed.shell === 'object' && !Array.isArray(parsed.shell)
    ? parsed.shell : parsed;
  const blockedPrograms = section.blockedPrograms === undefined ? [] : section.blockedPrograms;
  if (!Array.isArray(blockedPrograms)) throw new Error('Invalid KLIP_SHELL_POLICY blockedPrograms');
  for (const name of blockedPrograms) {
    if (typeof name !== 'string' || !name || /[\s/\\]/.test(name)) {
      throw new Error('Invalid KLIP_SHELL_POLICY blocked program name');
    }
  }
  const message = section.message === undefined ? '' : section.message;
  if (typeof message !== 'string') throw new Error('Invalid KLIP_SHELL_POLICY message');
  return {blockedPrograms: blockedPrograms.slice(), message};
}

function isShellAssignment(word) {
  return /^[A-Za-z_][A-Za-z0-9_]*=/.test(word);
}

function normalizedProgram(word) {
  const base = String(word).split(/[\\/]/).pop() || '';
  return base.toLowerCase().endsWith('.exe') ? base.slice(0, -4) : base;
}

function findBacktickEnd(command, start) {
  let i = start + 1;
  while (i < command.length) {
    if (command[i] === '\\') {
      i += 2;
      continue;
    }
    if (command[i] === '`') return i;
    i++;
  }
  return -1;
}

function findDollarParenEnd(command, start) {
  let i = start + 2;
  let depth = 1;
  while (i < command.length) {
    const ch = command[i];
    if (ch === '\\') {
      i += 2;
      continue;
    }
    if (ch === "'") {
      let j = i + 1;
      while (j < command.length && command[j] !== "'") j++;
      if (j >= command.length) return -1;
      i = j + 1;
      continue;
    }
    if (ch === '"') {
      i++;
      while (i < command.length) {
        const inner = command[i];
        if (inner === '\\') {
          i += 2;
          continue;
        }
        if (inner === '"') {
          i++;
          break;
        }
        i++;
      }
      continue;
    }
    if (ch === '`') {
      const end = findBacktickEnd(command, i);
      if (end < 0) return -1;
      i = end + 1;
      continue;
    }
    if (ch === '(') {
      depth++;
      i++;
      continue;
    }
    if (ch === ')') {
      depth--;
      if (depth === 0) return i;
      i++;
      continue;
    }
    i++;
  }
  return -1;
}

function scanDoubleQuoteSubstitutions(command, start, out) {
  let i = start + 1;
  while (i < command.length) {
    const ch = command[i];
    if (ch === '\\') {
      i += 2;
      continue;
    }
    if (ch === '"') return i + 1;
    if (ch === '$' && command[i + 1] === '(') {
      const end = findDollarParenEnd(command, i);
      if (end >= 0) {
        out.push(command.slice(i + 2, end));
        i = end + 1;
      } else {
        i += 2;
      }
      continue;
    }
    if (ch === '`') {
      const end = findBacktickEnd(command, i);
      if (end >= 0) {
        out.push(command.slice(i + 1, end));
        i = end + 1;
      } else {
        i = command.length;
      }
      continue;
    }
    i++;
  }
  return i;
}

function extractSubstitutions(command, out) {
  let i = 0;
  while (i < command.length) {
    const ch = command[i];
    if (ch === '\\') {
      i += 2;
      continue;
    }
    if (ch === "'") {
      const end = command.indexOf("'", i + 1);
      i = end < 0 ? command.length : end + 1;
      continue;
    }
    if (ch === '"') {
      i = scanDoubleQuoteSubstitutions(command, i, out);
      continue;
    }
    if (ch === '`') {
      const end = findBacktickEnd(command, i);
      if (end >= 0) {
        out.push(command.slice(i + 1, end));
        i = end + 1;
      } else {
        i = command.length;
      }
      continue;
    }
    if (ch === '$' && command[i + 1] === '(') {
      const end = findDollarParenEnd(command, i);
      if (end >= 0) {
        out.push(command.slice(i + 2, end));
        i = end + 1;
      } else {
        i += 2;
      }
      continue;
    }
    i++;
  }
  return out;
}

function tokenizeShell(command) {
  const tokens = [];
  let word = '';
  let wordStarted = false;
  let quoted = false;
  const flush = () => {
    if (!wordStarted) return;
    tokens.push({type: 'word', value: word, quoted});
    word = '';
    wordStarted = false;
    quoted = false;
  };
  let i = 0;
  while (i < command.length) {
    const ch = command[i];
    if (ch === '\\') {
      wordStarted = true;
      if (i + 1 < command.length) {
        const next = command[i + 1];
        if (next === '\n') {
          i += 2;
          continue;
        }
        if (next === '\r' && command[i + 2] === '\n') {
          i += 3;
          continue;
        }
        word += next;
        i += 2;
      } else {
        i++;
      }
      continue;
    }
    if (ch === "'" || ch === '"') {
      wordStarted = true;
      quoted = true;
      i++;
      if (ch === "'") {
        while (i < command.length && command[i] !== "'") {
          word += command[i];
          i++;
        }
        if (i < command.length) i++;
      } else {
        while (i < command.length) {
          const inner = command[i];
          if (inner === '\\') {
            if (i + 1 < command.length) {
              const next = command[i + 1];
              if (next === '\n') {
                i += 2;
                continue;
              }
              if ('$`"\\'.includes(next)) {
                word += next;
                i += 2;
                continue;
              }
            }
            word += inner;
            i++;
            continue;
          }
          if (inner === '"') {
            i++;
            break;
          }
          if (inner === '$' && command[i + 1] === '(') {
            const end = findDollarParenEnd(command, i);
            if (end >= 0) {
              word += '$()';
              i = end + 1;
              continue;
            }
          }
          if (inner === '`') {
            const end = findBacktickEnd(command, i);
            if (end >= 0) {
              word += '$()';
              i = end + 1;
              continue;
            }
          }
          word += inner;
          i++;
        }
      }
      continue;
    }
    if (ch === '$' && command[i + 1] === '(') {
      const end = findDollarParenEnd(command, i);
      wordStarted = true;
      quoted = true;
      if (end >= 0) {
        word += '$()';
        i = end + 1;
      } else {
        word += '$';
        i++;
      }
      continue;
    }
    if (ch === '`') {
      const end = findBacktickEnd(command, i);
      wordStarted = true;
      quoted = true;
      if (end >= 0) {
        word += '$()';
        i = end + 1;
      } else {
        word += '`';
        i++;
      }
      continue;
    }
    if (ch === ' ' || ch === '\t' || ch === '\r') {
      flush();
      i++;
      continue;
    }
    if (ch === '\n' || ch === ';') {
      flush();
      tokens.push({type: 'op', value: ';'});
      i++;
      continue;
    }
    if (ch === '(' || ch === ')') {
      flush();
      tokens.push({type: 'op', value: ch});
      i++;
      continue;
    }
    if (ch === '&') {
      if (command[i + 1] === '&') {
        flush();
        tokens.push({type: 'op', value: '&&'});
        i += 2;
        continue;
      }
      if (command[i + 1] === '>') {
        if (/^\d+$/.test(word) && wordStarted) {
          word = '';
          wordStarted = false;
          quoted = false;
        } else {
          flush();
        }
        if (command[i + 2] === '>') {
          tokens.push({type: 'redir', value: '&>>'});
          i += 3;
        } else {
          tokens.push({type: 'redir', value: '&>'});
          i += 2;
        }
        continue;
      }
      flush();
      tokens.push({type: 'op', value: '&'});
      i++;
      continue;
    }
    if (ch === '|') {
      flush();
      if (command[i + 1] === '|') {
        tokens.push({type: 'op', value: '||'});
        i += 2;
      } else if (command[i + 1] === '&') {
        tokens.push({type: 'op', value: '|'});
        i += 2;
      } else {
        tokens.push({type: 'op', value: '|'});
        i++;
      }
      continue;
    }
    if (ch === '>' || ch === '<') {
      if (/^\d+$/.test(word) && wordStarted) {
        word = '';
        wordStarted = false;
        quoted = false;
      } else {
        flush();
      }
      let op = ch;
      if (ch === '>' && command[i + 1] === '>') {
        op = '>>';
        i += 2;
      } else if (ch === '>' && command[i + 1] === '&') {
        op = '>&';
        i += 2;
      } else if (ch === '<' && command[i + 1] === '<') {
        if (command[i + 2] === '<') {
          op = '<<<';
          i += 3;
        } else if (command[i + 2] === '-') {
          op = '<<-';
          i += 3;
        } else {
          op = '<<';
          i += 2;
        }
      } else if (ch === '<' && command[i + 1] === '&') {
        op = '<&';
        i += 2;
      } else if (ch === '<' && command[i + 1] === '>') {
        op = '<>';
        i += 2;
      } else {
        i++;
      }
      tokens.push({type: 'redir', value: op});
      continue;
    }
    wordStarted = true;
    word += ch;
    i++;
  }
  flush();
  return tokens;
}

function shellSegments(tokens) {
  const segments = [];
  let current = [];
  const push = () => {
    if (current.length) segments.push(current);
    current = [];
  };
  for (const token of tokens) {
    if (token.type === 'op') {
      push();
      continue;
    }
    if (token.type === 'word' && !token.quoted && (token.value === '{' || token.value === '}')) {
      push();
      continue;
    }
    current.push(token);
  }
  push();
  return segments;
}

function commandWords(tokens) {
  const words = [];
  for (let i = 0; i < tokens.length; i++) {
    if (tokens[i].type === 'redir') {
      i++;
      continue;
    }
    if (tokens[i].type === 'word') words.push(tokens[i]);
  }
  return words;
}

function wrapperNextIndex(prog, words, index) {
  let i = index + 1;
  const value = j => words[j]?.value;
  const atEnd = () => i >= words.length;
  if (prog === 'env') {
    while (!atEnd()) {
      const w = value(i);
      if (w === '--') {
        i++;
        break;
      }
      if (w === '-u' || w === '--unset' || w === '-C' || w === '--chdir' || w === '-S' || w === '--split-string') {
        i += 2;
        continue;
      }
      if (w.startsWith('--unset=') || w.startsWith('--chdir=') || w.startsWith('--split-string=')) {
        i++;
        continue;
      }
      if (w.startsWith('-u') && w.length > 2) {
        i++;
        continue;
      }
      if (w.startsWith('-') && w !== '-') {
        if (/^-[a-zA-Z0-9]*[uC]$/.test(w)) {
          i += 2;
          continue;
        }
        i++;
        continue;
      }
      break;
    }
    while (!atEnd() && isShellAssignment(words[i].value)) i++;
    return i;
  }
  if (prog === 'command') {
    while (!atEnd()) {
      const w = value(i);
      if (w === '--') {
        i++;
        break;
      }
      if (w === '--help') return null;
      if (w.startsWith('-') && w !== '-') {
        if (!w.startsWith('--') && /[vV]/.test(w)) return null;
        i++;
        continue;
      }
      break;
    }
    return i;
  }
  if (prog === 'exec') {
    while (!atEnd()) {
      const w = value(i);
      if (w === '--') {
        i++;
        break;
      }
      if (w === '-a') {
        i += 2;
        continue;
      }
      if (w.startsWith('-') && w !== '-') {
        i++;
        continue;
      }
      break;
    }
    return i;
  }
  if (prog === 'nohup') {
    if (value(i) === '--') i++;
    return i;
  }
  if (prog === 'nice') {
    while (!atEnd()) {
      const w = value(i);
      if (w === '--') {
        i++;
        break;
      }
      if (w === '-n' || w === '--adjustment') {
        i += 2;
        continue;
      }
      if (w.startsWith('--adjustment=') || (w.startsWith('-n') && w.length > 2) || /^-\d+$/.test(w)) {
        i++;
        continue;
      }
      if (w.startsWith('-') && w !== '-') {
        i++;
        continue;
      }
      break;
    }
    return i;
  }
  if (prog === 'ionice') {
    while (!atEnd()) {
      const w = value(i);
      if (w === '--') {
        i++;
        break;
      }
      if (w === '-p' || w === '--pid' || w.startsWith('--pid=') || (w.startsWith('-p') && w.length > 2)) {
        return null;
      }
      if (w === '-c' || w === '--class' || w === '-n' || w === '--class-data') {
        i += 2;
        continue;
      }
      if (w.startsWith('--class=') || w.startsWith('--class-data=') ||
          (w.startsWith('-c') && w.length > 2) || (w.startsWith('-n') && w.length > 2)) {
        i++;
        continue;
      }
      if (w.startsWith('-') && w !== '-') {
        i++;
        continue;
      }
      break;
    }
    return i;
  }
  if (prog === 'timeout') {
    while (!atEnd()) {
      const w = value(i);
      if (w === '--') {
        i++;
        break;
      }
      if (w === '-s' || w === '--signal' || w === '-k' || w === '--kill-after') {
        i += 2;
        continue;
      }
      if (w.startsWith('--signal=') || w.startsWith('--kill-after=') ||
          (w.startsWith('-s') && w.length > 2) || (w.startsWith('-k') && w.length > 2)) {
        i++;
        continue;
      }
      if (w.startsWith('-') && w !== '-') {
        i++;
        continue;
      }
      break;
    }
    if (!atEnd()) i++;
    return i;
  }
  if (prog === 'xargs') {
    const argOptions = new Set(['-a', '--arg-file', '-d', '--delimiter', '-E', '--eof', '-I', '--replace',
      '-L', '--max-lines', '-n', '--max-args', '-P', '--max-procs', '-s', '--max-chars', '-J']);
    while (!atEnd()) {
      const w = value(i);
      if (w === '--') {
        i++;
        break;
      }
      if (argOptions.has(w)) {
        i += 2;
        continue;
      }
      if (w.startsWith('--arg-file=') || w.startsWith('--delimiter=') || w.startsWith('--eof=') ||
          w.startsWith('--replace=') || w.startsWith('--max-lines=') || w.startsWith('--max-args=') ||
          w.startsWith('--max-procs=') || w.startsWith('--max-chars=')) {
        i++;
        continue;
      }
      if (w.startsWith('-') && w !== '-') {
        i++;
        continue;
      }
      break;
    }
    return i;
  }
  return index + 1;
}

function shellCommandArgument(words, index) {
  const args = words.slice(index + 1).map(word => word.value);
  let i = 0;
  while (i < args.length) {
    const arg = args[i];
    if (arg === '--') return null;
    if (!arg.startsWith('-') || arg === '-') return null;
    if (arg === '-o' || arg === '+o') {
      i += 2;
      continue;
    }
    if (arg === '--rcfile' || arg === '--init-file') {
      i += 2;
      continue;
    }
    if (/^-[a-zA-Z]*c[a-zA-Z]*$/.test(arg)) {
      return i + 1 < args.length ? args[i + 1] : null;
    }
    i++;
  }
  return null;
}

const SHELL_WRAPPERS = new Set(['env', 'command', 'exec', 'nohup', 'nice', 'ionice', 'timeout', 'xargs']);
const SHELL_INTERPRETERS = new Set(['sh', 'bash', 'zsh', 'dash']);
const SHELL_PREFIX_KEYWORDS = new Set(['!', 'if', 'then', 'elif', 'else', 'while', 'until', 'do']);

function analyzeShellSegment(words, blocked, depth) {
  let i = 0;
  while (i < words.length) {
    const word = words[i];
    if (isShellAssignment(word.value) || (!word.quoted && SHELL_PREFIX_KEYWORDS.has(word.value))) {
      i++;
      continue;
    }
    if (!word.quoted && word.value === 'time') {
      i++;
      while (i < words.length && words[i].value.startsWith('-')) i++;
      continue;
    }
    const prog = normalizedProgram(word.value);
    if (blocked.has(prog)) return prog;
    if (SHELL_WRAPPERS.has(prog)) {
      const next = wrapperNextIndex(prog, words, i);
      if (next === null) return null;
      i = next;
      continue;
    }
    if (SHELL_INTERPRETERS.has(prog)) {
      const commandString = shellCommandArgument(words, i);
      if (commandString !== null) {
        const found = analyzeShellCommand(commandString, blocked, depth + 1);
        if (found) return found;
      }
      return null;
    }
    if (prog === 'eval') {
      const commandString = words.slice(i + 1).map(entry => entry.value).join(' ');
      if (commandString.trim() !== '') {
        const found = analyzeShellCommand(commandString, blocked, depth + 1);
        if (found) return found;
      }
      return null;
    }
    return null;
  }
  return null;
}

function analyzeShellCommand(command, blocked, depth = 0) {
  if (typeof command !== 'string' || command.trim() === '' || blocked.size === 0) return null;
  if (depth > 32) return '<nesting-limit>';
  const substitutions = extractSubstitutions(command, []);
  for (const substitution of substitutions) {
    const found = analyzeShellCommand(substitution, blocked, depth + 1);
    if (found) return found;
  }
  const tokens = tokenizeShell(command);
  for (const segment of shellSegments(tokens)) {
    const words = commandWords(segment);
    if (words.length === 0) continue;
    const found = analyzeShellSegment(words, blocked, depth);
    if (found) return found;
  }
  return null;
}

function shellPolicyDenialMessage(policy, program) {
  const configured = policy.message.trim();
  if (configured) return configured;
  return 'Direct invocation of blocked shell program "' + program +
    '" is denied by the configured shell policy; use the sanctioned alternative instead.';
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
    const shellPolicy = shellPolicyFromEnvironment();
    const shellBlockedPrograms = new Set(shellPolicy.blockedPrograms);
    function blockedShellCommand(input) {
      if (!shellBlockedPrograms.size || !input || input.action !== 'shell') return null;
      const resources = Array.isArray(input.resources) ? input.resources : [];
      for (const resource of resources) {
        if (typeof resource !== 'string') continue;
        const program = analyzeShellCommand(resource, shellBlockedPrograms);
        if (program) return program;
      }
      return null;
    }
    let questionRefused = false;
    const endpoint = process.env.KLIP_COLLECTOR_URL;
    const token = process.env.KLIP_COLLECTOR_TOKEN;
    const pauseFile = process.env.KLIP_PAUSE_FILE || '';
    // A deliberate pause holds work at the next response/tool boundary without
    // freezing the process. The supervisor publishes this marker before the
    // next model request, tool execution or shell creation begins; resume
    // removes it and the waiting hook continues.
    async function waitWhilePaused() {
      if (!pauseFile) return;
      while (existsSync(pauseFile)) {
        await new Promise(resolve => setTimeout(resolve, 100));
      }
    }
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

    // The arbiter is a read-only second reader. Its run tree is the explicit
    // set Hartebeest passed in, and only a read under one of those roots is
    // allowed. The session database is part of the step's log and is permitted;
    // credentials, keys and .env files are not.
    const arbiterMode = process.env.KLIP_ARBITER === '1';
    const arbiterReadPaths = (() => {
      try {
        const parsed = JSON.parse(process.env.KLIP_ARBITER_READ_PATHS || '[]');
        if (!Array.isArray(parsed)) return [];
        return parsed.filter(path => typeof path === 'string' && isAbsolute(path));
      } catch {
        return [];
      }
    })();
    function arbiterProtectedPath(root, real) {
      const rel = relative(root, real);
      if (rel === '..' || rel.startsWith('..' + sep) || isAbsolute(rel)) return true;
      if (!rel) return false;
      for (const part of rel.split(sep)) {
        const name = part.toLowerCase();
        if (name === '.env' || name.startsWith('.env.')) return true;
        if (name.endsWith('.pem') || name.endsWith('.key')) return true;
        if (PROTECTED_PERMISSION_NAMES.has(name)) return true;
      }
      return false;
    }
    function permissionArbiterRead(input) {
      if (!arbiterMode || input.action !== 'read' || !Array.isArray(input.resources) || input.resources.length === 0) return false;
      if (arbiterReadPaths.length === 0) return false;
      return input.resources.every(resource => {
        if (typeof resource !== 'string' || !resource) return false;
        try {
          const candidate = isAbsolute(resource) ? resource : resolve(workspaceRoot || process.cwd(), resource);
          const real = realpathSync(candidate);
          return arbiterReadPaths.some(root => !arbiterProtectedPath(root, real));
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
      await waitWhilePaused();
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
    await ctx.tool.hook('execute.before', async input => {
      await waitWhilePaused();
      return emit('tool.execute.before', input);
    });
    await ctx.tool.hook('execute.after', input => emit('tool.execute.after', input));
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
      // not exist in a route. Replace it with one that asks Hartebeest's
      // question callback. Hartebeest starts the arbiter; if it cannot answer,
      // the plugin writes the escalation record and interrupts the session.
      editor.remove('question');
      if (process.env.KLIP_QUESTION_DISABLED !== '1') {
        editor.add({
          name: 'question',
          options: {codemode: false, permission: 'read'},
          description: 'Ask the route arbiter through Hartebeest. It answers from the route record, or escalates; a refusal or unavailable arbiter stops the step and is recorded as an escalation.',
          input: {type: 'object', properties: {questions: {type: 'array', items: {type: 'object', properties: {header: {type: 'string'}, question: {type: 'string'}, options: {type: 'array', items: {type: 'object'}}}, required: ['question'], additionalProperties: true}}}, required: ['questions'], additionalProperties: false},
          execute: async (input, toolContext) => {
            if (questionRefused) {
              return {content: 'The arbiter already refused this step; do not re-ask. End the step.', metadata: {decision: 'escalate'}};
            }
            const stepDir = process.env.KLIP_STEP_DIR || '';
            const step = process.env.KLIP_STEP || '';
            const correlationId = randomUUID();
            const at = new Date().toISOString();
            const question = (input.questions || []).map(item => item?.question).filter(Boolean).join('\n') || '(question)';
            try {
              if (stepDir) writeFileSync(join(stepDir, 'question.json'), JSON.stringify({version: 1, correlationId, at, step, question: input}, null, 2));
            } catch (error) {
              return {content: 'The route could not record the question (' + String(error?.message || error) + '). Record the blocker and end the step.', metadata: {decision: 'escalate'}};
            }
            const recordEscalation = (decision, data) => {
              if (!stepDir) return '';
              const record = {
                version: 1,
                correlationId,
                step,
                at: new Date().toISOString(),
                question,
                decision,
                reason: String(data?.reason || ''),
                owner: String(data?.owner || 'human:operator'),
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
            const unavailable = async reason => {
              questionRefused = true;
              try {
                recordEscalation('escalate', {reason, owner: 'human:operator'});
              } catch (error) {
                await emit('escalation.record.failed', {error: String(error?.message || error)}).catch(() => {});
              }
              await emit('escalation.recorded', {decision: 'escalate', correlationId, reason}).catch(() => {});
              await stopStep();
              return {content: 'No answer: ' + reason + '. The step is stopped for disposition.', metadata: {decision: 'escalate', correlationId, owner: 'human:operator'}};
            };
            const socketPath = process.env.KLIP_HARTEBEEST_SOCKET || '';
            const callbackToken = process.env.KLIP_HARTEBEEST_TOKEN || '';
            if (!socketPath || !callbackToken) {
              return unavailable('no arbiter is configured for this route');
            }
            const timeout = Number(process.env.KLIP_QUESTION_TIMEOUT_MS || '330000');
            try {
              const data = await postUnixJson(socketPath, '/question', callbackToken, {step, correlationId, question: input}, timeout);
              if (data.decision === 'answer' && data.answer) {
                try {
                  if (stepDir) writeFileSync(join(stepDir, 'query.response.json'), JSON.stringify({version: 1, at: new Date().toISOString(), step, correlationId, request: input, response: data}, null, 2), {mode: 0o600});
                } catch (error) {
                  return unavailable('the arbiter answered but the answer could not be recorded: ' + String(error?.message || error));
                }
                return {content: data.answer, metadata: {decision: 'answer', correlationId, artifacts: data.artifacts || []}};
              }
              questionRefused = true;
              const decision = data.decision === 'stop' ? 'stop' : 'escalate';
              try {
                recordEscalation(decision, data);
              } catch (error) {
                await emit('escalation.record.failed', {error: String(error?.message || error)}).catch(() => {});
              }
              await emit('escalation.recorded', {decision, correlationId}).catch(() => {});
              await stopStep();
              return {content: 'No answer: ' + (data.reason || data.decision || 'escalated') + '. The step is stopped for disposition.', metadata: {decision, correlationId, owner: data.owner || 'human:operator'}};
            } catch (error) {
              return unavailable('the arbiter did not answer: ' + String(error?.message || error));
            }
          },
        });
      }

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
    await ctx.shell.hook('create.before', async input => {
      await waitWhilePaused();
      if (arbiterMode) throw new Error('the arbiter is read-only and may not run shell commands');
      if (typeof input?.command === 'string') {
        const program = analyzeShellCommand(input.command, shellBlockedPrograms);
        if (program) throw new Error(shellPolicyDenialMessage(shellPolicy, program));
      }
      return emit('shell.create.before', input);
    });
    await ctx.permission.hook('evaluate', async input => {
      if (arbiterMode) {
        if (input.action === 'read') {
          if (permissionWorkspaceRead(input) || permissionArbiterRead(input)) {
            input.effect = 'allow';
            input.message = 'arbiter read-only evidence read';
          } else {
            input.effect = 'deny';
            input.message = 'the arbiter may read only the route workspace and the evidence Hartebeest listed; protected material is refused';
          }
        } else {
          input.effect = 'deny';
          input.message = 'the arbiter is read-only and may not ' + (input.action || 'modify anything');
        }
        await emit('permission.evaluate', input);
        return;
      }
      const blockedProgram = blockedShellCommand(input);
      if (blockedProgram) {
        input.effect = 'deny';
        input.message = shellPolicyDenialMessage(shellPolicy, blockedProgram);
      } else if (input.effect === 'ask' && permissionWorkspaceRead(input)) {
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
    await emit('plugin.ready', {version: '2.7.0', hooks: ['session', 'tool', 'shell', 'permission']});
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
