#!/usr/bin/env node
// wd: drives the installed Firefox or Safari through W3C WebDriver (geckodriver, safaridriver)
// with the agent-browser commands e2e/run.sh uses, so the same real-browser checks run in every
// browser. agent-browser itself only drives Chromium.
//
//   node e2e/wd.mjs --session NAME open URL | eval JS | click CSS | dblclick CSS | fill CSS TEXT | press KEY
//                   | set viewport W H | screenshot FILE | errors | passkey | tab new [URL] | tab close | close
//
//   AIPM_WD_URL      the driver, for example http://127.0.0.1:4444
//   AIPM_WD_BROWSER  firefox or safari
//   AIPM_WD_PROFILE  Firefox profile directory (e2e/run.sh makes one that allows phone widths)
//   AIPM_WD_HEADED   set to watch Firefox; Safari always shows its window
//   AIPM_WD_STATE    directory for the session files, one per --session name
//
// The WebDriver session lives in the driver; each call reads its id from the session file, so
// there is no daemon.
import { readFile, writeFile, rm, mkdir } from 'node:fs/promises'
import { join } from 'node:path'
import { tmpdir } from 'node:os'
import { pathToFileURL } from 'node:url'

const ELEMENT = 'element-6066-11e4-a52e-4f735466cecf'
const FIND_TIMEOUT_MS = 5000
const RETRY_PAUSE_MS = 100
const PAGE_TIMEOUT_MS = 30000
const VIEWPORT_TRIES = 4
const SESSION_NAME = /^[A-Za-z0-9_.-]+$/
// Errors that mean "not yet": the page is still rendering or something is briefly on top.
const RETRYABLE = new Set(['no such element', 'element click intercepted', 'element not interactable', 'stale element reference'])
const USAGE = 'usage: wd.mjs --session NAME open URL | eval JS | click CSS | dblclick CSS | fill CSS TEXT | press KEY | set viewport W H | screenshot FILE | errors | passkey | tab new [URL] | tab close | close'

const KEYS = {
  Enter: '', Tab: '', Escape: '', Esc: '', Backspace: '', Delete: '',
  Space: ' ', ArrowLeft: '', ArrowUp: '', ArrowRight: '', ArrowDown: '',
  Home: '', End: '', PageUp: '', PageDown: '',
  Shift: '', Control: '', Alt: '', Meta: '',
}

// Collects uncaught errors for the errors command. Installed after each page load, so an error
// thrown while the page first starts is not seen (WebDriver classic cannot run code before it).
const WATCH_ERRORS = `if (!window.__aipmWdErrors) {
  window.__aipmWdErrors = [];
  addEventListener('error', e => window.__aipmWdErrors.push(String(e.message || e.error)));
  addEventListener('unhandledrejection', e => window.__aipmWdErrors.push('Unhandled rejection: ' + String(e.reason)));
}`

// Evaluates an expression like agent-browser's eval: promises are awaited, undefined survives.
const EVAL = `const src = arguments[0], done = arguments[arguments.length - 1];
const fail = e => done({ ok: false, e: String(e && e.stack || e) });
try {
  Promise.resolve((0, eval)(src)).then(v => done({ ok: true, v: v === undefined ? null : v, u: v === undefined }), fail);
} catch (e) { fail(e) }`

export class WdError extends Error {
  constructor(code, message) {
    super(`${code}: ${message}`)
    this.code = code
  }
}

class UsageError extends Error {}

export function parseCli(argv) {
  const at = argv.indexOf('--session')
  const session = at >= 0 ? argv[at + 1] : 'default'
  if (typeof session !== 'string' || !SESSION_NAME.test(session)) {
    throw new UsageError(`the session name must be letters, digits, dot, dash or underscore: ${session}`)
  }
  const rest = at >= 0 ? [...argv.slice(0, at), ...argv.slice(at + 2)] : argv
  const [cmd, ...args] = rest
  return { session, cmd, args }
}

export function keyActions(spec) {
  const parts = spec.length > 1 && spec.includes('+') ? spec.split('+') : [spec]
  const values = parts.map(p => KEYS[p] ?? ([...p].length === 1 ? p : null))
  if (values.includes(null)) throw new UsageError(`unknown key: ${spec}`)
  return [
    ...values.map(value => ({ type: 'keyDown', value })),
    ...[...values].reverse().map(value => ({ type: 'keyUp', value })),
  ]
}

// What fill types into a field holding `current`: when it has text, select all and delete it
// with the keyboard first, as a person does. WebDriver's own clear is not used: it empties the
// field without the input events typing makes, so a field that keeps its state in the page
// (React, UI SDK) holds on to the old text and the new text is added to it. An empty field gets
// no Backspace, which some fields take as "go back" (the palette leaves its note mode).
// A modifier in element send keys stays down until it is pressed again; geckodriver ignores the
// NULL key that should release it, and the text would then be typed as shortcuts.
export function fillKeys(text, current, platform = process.platform) {
  if (!current) return text
  const mod = platform === 'darwin' ? '\uE03D' : '\uE009'
  return mod + 'a' + mod + '\uE003' + text
}

export function formatResult(value) {
  return value === undefined ? 'undefined' : JSON.stringify(value)
}

export function capabilities(browser, env) {
  if (browser === 'firefox') {
    const args = [
      ...(env.AIPM_WD_HEADED ? [] : ['-headless']),
      '-no-remote', // the human's own Firefox may be open; never hand the test over to it
      ...(env.AIPM_WD_PROFILE ? ['-profile', env.AIPM_WD_PROFILE] : []),
    ]
    // For the command passkey: a device in software, and never the one of the machine.
    const prefs = { 'security.webauth.webauthn_enable_softtoken': true, 'security.webauth.webauthn_enable_usbtoken': false }
    return { capabilities: { alwaysMatch: { browserName: 'firefox', 'moz:firefoxOptions': { args, prefs } } } }
  }
  if (browser === 'safari') return { capabilities: { alwaysMatch: { browserName: 'safari' } } }
  throw new UsageError(`AIPM_WD_BROWSER must be firefox or safari, not ${browser || 'empty'}`)
}

// windowFor is the window size that gives the page the wanted viewport, given what a window of
// size win gave it.
export function windowFor(want, win, inner) {
  return { width: win.width + want.width - inner.width, height: win.height + want.height - inner.height }
}

const sleep = ms => new Promise(resolve => setTimeout(resolve, ms))

async function call(base, method, path, body) {
  const res = await fetch(base + path, {
    method,
    headers: body === undefined ? {} : { 'content-type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const text = await res.text()
  let data
  try {
    data = JSON.parse(text)
  } catch {
    throw new WdError('invalid response', `${method} ${path} answered ${res.status}: ${text.slice(0, 200)}`)
  }
  const value = data?.value
  if (!res.ok || (value && typeof value === 'object' && typeof value.error === 'string')) {
    throw new WdError(value?.error ?? `http ${res.status}`, value?.message ?? text.slice(0, 200))
  }
  return value
}

async function retrying(fn, timeoutMs = FIND_TIMEOUT_MS) {
  const deadline = Date.now() + timeoutMs
  for (;;) {
    try {
      return await fn()
    } catch (e) {
      if (!RETRYABLE.has(e.code) || Date.now() >= deadline) throw e
      await sleep(RETRY_PAUSE_MS)
    }
  }
}

function stateFile(env, session) {
  return join(env.AIPM_WD_STATE || tmpdir(), `wd-${session}.json`)
}

async function readState(file) {
  try {
    const saved = JSON.parse(await readFile(file, 'utf8'))
    return typeof saved?.id === 'string' ? saved : null
  } catch (e) {
    if (e.code === 'ENOENT') return null
    throw new Error(`the session file ${file} cannot be read: ${e.message}`)
  }
}

// connect returns a function that sends commands to the session, starting one if needed.
async function connect(env, session, { start = true } = {}) {
  const base = env.AIPM_WD_URL
  if (!base) throw new UsageError('AIPM_WD_URL is not set: start geckodriver or safaridriver and point it there')
  const file = stateFile(env, session)
  let saved = await readState(file)
  if (!saved && !start) return null
  if (!saved) {
    const v = await call(base, 'POST', '/session', capabilities(env.AIPM_WD_BROWSER, env))
    saved = { id: v.sessionId }
    await call(base, 'POST', `/session/${saved.id}/timeouts`, { implicit: 0, pageLoad: PAGE_TIMEOUT_MS, script: PAGE_TIMEOUT_MS })
    await mkdir(env.AIPM_WD_STATE || tmpdir(), { recursive: true })
    await writeFile(file, JSON.stringify(saved))
  }
  const wd = (method, path, body) => call(base, method, `/session/${saved.id}${path}`, body)
  return { wd, file, id: saved.id, base }
}

async function find(wd, css) {
  const found = await wd('POST', '/element', { using: 'css selector', value: css })
  return found[ELEMENT]
}

async function open(wd, url) {
  await wd('POST', '/url', { url })
  await wd('POST', '/execute/sync', { script: WATCH_ERRORS, args: [] })
}

async function setViewport(wd, width, height) {
  const want = { width: Number(width), height: Number(height) }
  if (!Number.isInteger(want.width) || !Number.isInteger(want.height) || want.width <= 0 || want.height <= 0) {
    throw new UsageError(`set viewport needs a width and a height in pixels, not ${width} ${height}`)
  }
  let size = want
  let inner = null
  for (let i = 0; i < VIEWPORT_TRIES; i++) {
    const win = await wd('POST', '/window/rect', { x: 0, y: 0, ...size })
    inner = await wd('POST', '/execute/sync', { script: 'return { width: innerWidth, height: innerHeight }', args: [] })
    if (inner.width === want.width && inner.height === want.height) return
    size = windowFor(want, win, inner)
  }
  throw new Error(`the viewport stays ${inner.width}x${inner.height}; the browser does not allow ${want.width}x${want.height}`)
}

const COMMANDS = {
  open: async ({ wd }, [url]) => { if (!url) throw new UsageError(USAGE); await open(wd, url) },
  eval: async ({ wd }, [src]) => {
    if (src === undefined) throw new UsageError(USAGE)
    const r = await wd('POST', '/execute/async', { script: EVAL, args: [src] })
    if (!r?.ok) throw new Error(r?.e ?? 'the expression failed')
    return formatResult(r.u ? undefined : r.v)
  },
  click: async ({ wd }, [css]) => {
    if (!css) throw new UsageError(USAGE)
    await retrying(async () => wd('POST', `/element/${await find(wd, css)}/click`, {}))
  },
  dblclick: async ({ wd }, [css]) => {
    if (!css) throw new UsageError(USAGE)
    const press = [{ type: 'pointerDown', button: 0 }, { type: 'pointerUp', button: 0 }]
    await retrying(async () => {
      const move = { type: 'pointerMove', duration: 0, x: 0, y: 0, origin: { [ELEMENT]: await find(wd, css) } }
      await wd('POST', '/actions', { actions: [{ type: 'pointer', id: 'mouse', parameters: { pointerType: 'mouse' }, actions: [move, ...press, ...press] }] })
    })
    await wd('DELETE', '/actions')
  },
  fill: async ({ wd }, [css, text]) => {
    if (!css || text === undefined) throw new UsageError(USAGE)
    await retrying(async () => {
      const el = await find(wd, css)
      const current = await wd('GET', `/element/${el}/property/value`)
      await wd('POST', `/element/${el}/value`, { text: fillKeys(text, current) })
    })
  },
  press: async ({ wd }, [key]) => {
    if (!key) throw new UsageError(USAGE)
    await wd('POST', '/actions', { actions: [{ type: 'key', id: 'keyboard', actions: keyActions(key) }] })
    await wd('DELETE', '/actions')
  },
  set: async ({ wd }, [what, width, height]) => {
    if (what !== 'viewport') throw new UsageError(USAGE)
    await setViewport(wd, width, height)
  },
  screenshot: async ({ wd }, [path]) => {
    if (!path) throw new UsageError(USAGE)
    await writeFile(path, Buffer.from(await wd('GET', '/screenshot'), 'base64'))
  },
  errors: async ({ wd }) => {
    const list = await wd('POST', '/execute/sync', { script: 'return window.__aipmWdErrors || []', args: [] })
    return list.join('\n')
  },
  passkey: async ({ wd }) => {
    await wd('POST', '/webauthn/authenticator', { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserConsenting: true, isUserVerified: true })
    return 'ready'
  },
  tab: async ({ wd }, [what, url]) => {
    if (what === 'close') {
      const left = await wd('DELETE', '/window')
      await wd('POST', '/window', { handle: left.at(-1) })
      return
    }
    if (what !== 'new') throw new UsageError(USAGE)
    const { handle } = await wd('POST', '/window/new', { type: 'tab' })
    await wd('POST', '/window', { handle })
    if (url) await open(wd, url)
  },
}

async function close(env, session) {
  const s = await connect(env, session, { start: false })
  if (!s) return
  try {
    await call(s.base, 'DELETE', `/session/${s.id}`)
  } finally {
    await rm(s.file, { force: true })
  }
}

// run carries out one command and says what to print and the exit code: 0 done, 1 failed, 2 usage.
export async function run(argv, env) {
  try {
    const { session, cmd, args } = parseCli(argv)
    if (cmd === 'close') {
      await close(env, session)
      return { code: 0, out: '', err: '' }
    }
    const command = COMMANDS[cmd]
    if (!command) throw new UsageError(USAGE)
    const out = await command(await connect(env, session), args)
    return { code: 0, out: out ?? '', err: '' }
  } catch (e) {
    return { code: e instanceof UsageError ? 2 : 1, out: '', err: e.message }
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const r = await run(process.argv.slice(2), process.env)
  if (r.out) process.stdout.write(r.out + '\n')
  if (r.err) process.stderr.write(`wd: ${r.err}\n`)
  process.exit(r.code)
}
