// Unit tests for e2e/wd.mjs, the WebDriver client that runs the real-browser checks in Firefox
// and Safari, and for the helpers in e2e/lib.sh. The HTTP flow is tested against a fake driver; the
// browsers themselves are exercised by e2e/run.sh. Run with: node --test e2e/
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { execFile, execFileSync } from 'node:child_process'
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { mkdtemp, readFile, rm, stat } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { parseCli, keyActions, fillKeys, formatResult, capabilities, windowFor, run } from './wd.mjs'

test('parseCli takes the session name from anywhere before the command', () => {
  assert.deepEqual(parseCli(['--session', 'e2e-1', 'click', '#go']), { session: 'e2e-1', cmd: 'click', args: ['#go'] })
  assert.deepEqual(parseCli(['open', 'http://x/']), { session: 'default', cmd: 'open', args: ['http://x/'] })
})

test('parseCli refuses a session name that is not safe in a file name', () => {
  assert.throws(() => parseCli(['--session', '../etc', 'close']), /session name/)
  assert.throws(() => parseCli(['--session']), /session name/)
})

test('keyActions presses and releases a named key', () => {
  assert.deepEqual(keyActions('Enter'), [{ type: 'keyDown', value: '' }, { type: 'keyUp', value: '' }])
  assert.deepEqual(keyActions('z'), [{ type: 'keyDown', value: 'z' }, { type: 'keyUp', value: 'z' }])
})

test('keyActions holds modifiers around the key and releases in reverse order', () => {
  assert.deepEqual(keyActions('Shift+Tab'), [
    { type: 'keyDown', value: '' }, { type: 'keyDown', value: '' },
    { type: 'keyUp', value: '' }, { type: 'keyUp', value: '' },
  ])
  assert.deepEqual(keyActions('+').map(a => a.value), ['+', '+'])
})

test('keyActions refuses a key it does not know', () => {
  assert.throws(() => keyActions('Hyper'), /unknown key/)
})

test('formatResult prints like agent-browser: JSON, and undefined as a word', () => {
  assert.equal(formatResult(true), 'true')
  assert.equal(formatResult('abc'), '"abc"')
  assert.equal(formatResult(null), 'null')
  assert.equal(formatResult(undefined), 'undefined')
  assert.equal(formatResult([1, 'a']), '[1,"a"]')
})

test('capabilities start Firefox headless on its own instance with the test profile', () => {
  const caps = capabilities('firefox', { AIPM_WD_PROFILE: '/p' }).capabilities.alwaysMatch
  assert.equal(caps.browserName, 'firefox')
  assert.deepEqual(caps['moz:firefoxOptions'].args, ['-headless', '-no-remote', '-profile', '/p'])
})

test('capabilities show the Firefox window when asked to', () => {
  const caps = capabilities('firefox', { AIPM_WD_HEADED: '1' }).capabilities.alwaysMatch
  assert.deepEqual(caps['moz:firefoxOptions'].args, ['-no-remote'])
})

test('capabilities have Firefox take its passkeys from software, not from the machine', () => {
  const { prefs } = capabilities('firefox', {}).capabilities.alwaysMatch['moz:firefoxOptions']
  assert.equal(prefs['security.webauth.webauthn_enable_softtoken'], true)
  assert.equal(prefs['security.webauth.webauthn_enable_usbtoken'], false)
})

test('capabilities ask for Safari, and refuse a browser they do not know', () => {
  assert.equal(capabilities('safari', {}).capabilities.alwaysMatch.browserName, 'safari')
  assert.throws(() => capabilities('lynx', {}), /AIPM_WD_BROWSER/)
})

test('windowFor adds the browser chrome to the wanted viewport', () => {
  assert.deepEqual(windowFor({ width: 390, height: 844 }, { width: 390, height: 844 }, { width: 390, height: 759 }), { width: 390, height: 929 })
})

// ---------------------------------------------------------------------------------------
// A fake WebDriver server: answers the endpoints wd.mjs uses and records the requests.

function fakeDriver({ chrome = { width: 0, height: 85 }, minWidth = 0, interceptClicks = 0, sessionError = null, evalValue = true, fieldValue = '' } = {}) {
  const calls = []
  let win = { x: 0, y: 0, width: 1024, height: 768 }
  let clicksLeftToIntercept = interceptClicks
  const reply = (res, status, value) => { res.writeHead(status, { 'content-type': 'application/json' }); res.end(JSON.stringify({ value })) }
  const server = createServer((req, res) => {
    let body = ''
    req.on('data', c => { body += c })
    req.on('end', () => {
      const json = body ? JSON.parse(body) : null
      calls.push({ method: req.method, path: req.url, body: json })
      const p = req.url.replace(/^\/session\/s1/, '')
      if (req.method === 'POST' && req.url === '/session') {
        return sessionError ? reply(res, 500, { error: 'session not created', message: sessionError }) : reply(res, 200, { sessionId: 's1', capabilities: {} })
      }
      if (p === '/window' && req.method === 'DELETE') return reply(res, 200, ['t1'])
      if (p === '/timeouts' || p === '/url' || p === '/actions' || p === '/window') return reply(res, 200, null)
      if (p === '/webauthn/authenticator') return reply(res, 200, 'a1')
      if (p === '/window/rect') { win = { ...win, ...json, width: Math.max(json.width, minWidth) }; return reply(res, 200, win) }
      if (p === '/element') return reply(res, 200, { 'element-6066-11e4-a52e-4f735466cecf': 'e1' })
      if (p === '/element/e1/click') {
        if (clicksLeftToIntercept > 0) { clicksLeftToIntercept -= 1; return reply(res, 400, { error: 'element click intercepted', message: 'covered' }) }
        return reply(res, 200, null)
      }
      if (p === '/element/e1/property/value') return reply(res, 200, fieldValue)
      if (p === '/element/e1/value') return reply(res, 200, null)
      if (p === '/execute/sync') {
        if (json.script.includes('innerWidth')) return reply(res, 200, { width: win.width - chrome.width, height: win.height - chrome.height })
        return reply(res, 200, null)
      }
      if (p === '/execute/async') return reply(res, 200, { ok: true, v: evalValue, u: false })
      if (req.method === 'DELETE' && p === '') return reply(res, 200, null)
      return reply(res, 404, { error: 'unknown command', message: `${req.method} ${req.url}` })
    })
  })
  return new Promise(resolve => server.listen(0, '127.0.0.1', () => {
    resolve({ url: `http://127.0.0.1:${server.address().port}`, calls, close: () => new Promise(r => server.close(r)) })
  }))
}

async function withDriver(opts, fn) {
  const driver = await fakeDriver(opts)
  const state = await mkdtemp(join(tmpdir(), 'aipm-wd-test-'))
  const env = { AIPM_WD_URL: driver.url, AIPM_WD_BROWSER: 'firefox', AIPM_WD_STATE: state }
  try {
    await fn({ driver, env, state, wd: (...argv) => run(['--session', 't', ...argv], env) })
  } finally {
    await driver.close()
    await rm(state, { recursive: true, force: true })
  }
}

test('the first command starts a session and later commands reuse it', () => withDriver({}, async ({ driver, wd }) => {
  assert.equal((await wd('open', 'http://127.0.0.1:1/')).code, 0)
  assert.equal((await wd('click', '#go')).code, 0)
  assert.equal(driver.calls.filter(c => c.method === 'POST' && c.path === '/session').length, 1)
  assert.ok(driver.calls.some(c => c.path === '/session/s1/url' && c.body.url === 'http://127.0.0.1:1/'))
}))

test('a click that lands on a covering element is tried again until it reaches the target', () => withDriver({ interceptClicks: 2 }, async ({ driver, wd }) => {
  const r = await wd('click', '[data-testid="go"]')
  assert.equal(r.code, 0, r.err)
  assert.equal(driver.calls.filter(c => c.path === '/session/s1/element/e1/click').length, 3)
}))

test('dblclick presses twice in the middle of the element, as one gesture', () => withDriver({}, async ({ driver, wd }) => {
  assert.equal((await wd('dblclick', '[data-testid="go"]')).code, 0)
  const [mouse] = driver.calls.find(c => c.path === '/session/s1/actions' && c.method === 'POST').body.actions
  assert.equal(mouse.type, 'pointer')
  assert.deepEqual(mouse.actions.map(a => a.type), ['pointerMove', 'pointerDown', 'pointerUp', 'pointerDown', 'pointerUp'])
  assert.deepEqual(mouse.actions[0].origin, { 'element-6066-11e4-a52e-4f735466cecf': 'e1' })
  assert.ok(driver.calls.some(c => c.path === '/session/s1/actions' && c.method === 'DELETE'))
}))

test('set viewport sizes the window so the page itself gets the wanted size', () => withDriver({ chrome: { width: 0, height: 85 } }, async ({ driver, wd }) => {
  const r = await wd('set', 'viewport', '390', '844')
  assert.equal(r.code, 0, r.err)
  const rects = driver.calls.filter(c => c.path === '/session/s1/window/rect').map(c => c.body)
  assert.deepEqual(rects.at(-1), { x: 0, y: 0, width: 390, height: 929 })
}))

test('set viewport fails loudly when the browser cannot be made that small', () => withDriver({ minWidth: 500 }, async ({ wd }) => {
  const r = await wd('set', 'viewport', '390', '844')
  assert.notEqual(r.code, 0)
  assert.match(r.err, /viewport/)
}))

test('eval prints the page result as JSON', () => withDriver({ evalValue: 'Shop' }, async ({ driver, wd }) => {
  const r = await wd('eval', 'document.title')
  assert.equal(r.out, '"Shop"')
  assert.equal(driver.calls.find(c => c.path === '/session/s1/execute/async').body.args[0], 'document.title')
}))

test('fillKeys deletes what is there with the keyboard before the text, as a person does', () => {
  assert.equal(fillKeys('abc', 'old', 'darwin'), '\uE03Da\uE03D\uE003abc') // Command down, A, Command up, Backspace
  assert.equal(fillKeys('abc', 'old', 'linux'), '\uE009a\uE009\uE003abc') // the same with Control
})

test('fillKeys only types into an empty field: Backspace there can mean go back', () => {
  assert.equal(fillKeys('abc', '', 'darwin'), 'abc')
  assert.equal(fillKeys('abc', null, 'linux'), 'abc')
})

test('fill replaces the text of a field by typing, never by WebDriver clear', () => withDriver({ fieldValue: 'Old notes' }, async ({ driver, wd }) => {
  const r = await wd('fill', '[data-testid="text"]', 'Write the notes')
  assert.equal(r.code, 0, r.err)
  assert.ok(!driver.calls.some(c => c.path.endsWith('/clear')), 'clear leaves fields that keep their own state holding the old text')
  assert.equal(driver.calls.find(c => c.path === '/session/s1/element/e1/value').body.text, fillKeys('Write the notes', 'Old notes'))
}))

test('fill types straight into an empty field', () => withDriver({}, async ({ driver, wd }) => {
  assert.equal((await wd('fill', '#q', 'webhook')).code, 0)
  assert.equal(driver.calls.find(c => c.path === '/session/s1/element/e1/value').body.text, 'webhook')
}))

test('press sends the key to the page and releases it', () => withDriver({}, async ({ driver, wd }) => {
  assert.equal((await wd('press', 'ArrowRight')).code, 0)
  const actions = driver.calls.find(c => c.path === '/session/s1/actions' && c.method === 'POST').body.actions[0].actions
  assert.deepEqual(actions.map(a => a.type), ['keyDown', 'keyUp'])
  assert.ok(driver.calls.some(c => c.path === '/session/s1/actions' && c.method === 'DELETE'))
}))

test('passkey gives the browser a device that says yes by itself', () => withDriver({}, async ({ driver, wd }) => {
  const r = await wd('passkey')
  assert.equal(r.code, 0, r.err)
  assert.equal(r.out, 'ready')
  const { body } = driver.calls.find(c => c.path === '/session/s1/webauthn/authenticator')
  assert.deepEqual(body, { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserConsenting: true, isUserVerified: true })
}))

test('tab close closes the tab and goes on in one that is left', () => withDriver({}, async ({ driver, wd }) => {
  assert.equal((await wd('tab', 'close')).code, 0)
  const at = driver.calls.findIndex(c => c.method === 'DELETE' && c.path === '/session/s1/window')
  assert.notEqual(at, -1)
  assert.deepEqual(driver.calls[at + 1], { method: 'POST', path: '/session/s1/window', body: { handle: 't1' } })
}))

test('close ends the session and forgets it', () => withDriver({}, async ({ driver, state, wd }) => {
  await wd('open', 'http://127.0.0.1:1/')
  assert.equal((await wd('close')).code, 0)
  assert.ok(driver.calls.some(c => c.method === 'DELETE' && c.path === '/session/s1'))
  await assert.rejects(stat(join(state, 'wd-t.json')))
}))

test('a browser that will not start says why', () => withDriver({ sessionError: "You must enable 'Allow remote automation'" }, async ({ wd }) => {
  const r = await wd('open', 'http://127.0.0.1:1/')
  assert.equal(r.code, 1)
  assert.match(r.err, /Allow remote automation/)
}))

test('an unknown command is a usage error', () => withDriver({}, async ({ wd }) => {
  const r = await wd('fly', 'away')
  assert.equal(r.code, 2)
  assert.match(r.err, /usage/)
}))

test('the session file holds only the session id', () => withDriver({}, async ({ state, wd }) => {
  await wd('open', 'http://127.0.0.1:1/')
  assert.deepEqual(JSON.parse(await readFile(join(state, 'wd-t.json'), 'utf8')), { id: 's1' })
}))

// The helpers of the shell scripts.
const e2e = dirname(fileURLToPath(import.meta.url))

test('no helper of the shell scripts is defined twice: the second would silently replace the first', () => {
  const names = (file) => [...readFileSync(join(e2e, file), 'utf8').matchAll(/^([a-z_0-9]+)\(\)/gm)].map((m) => m[1])
  for (const script of ['run.sh', 'live.sh', 'vault.sh']) {
    const all = [...names('lib.sh'), ...names(script)]
    assert.deepEqual(all.filter((n, i) => all.indexOf(n) !== i), [], script)
  }
})

test('the driver may run on another machine: it is used as it is, with the profile that lies there', async () => {
  const profile = 'C:\\Temp\\aipm-e2e\\profile1'
  await withDriver({ evalValue: 'Firefox on Windows' }, async ({ driver, env }) => {
    const script = `ROOT=${JSON.stringify(join(e2e, '..'))}; BROWSER=firefox; SESSION=s; WDPORT=1; WORK=${JSON.stringify(env.AIPM_WD_STATE)}
. ${JSON.stringify(join(e2e, 'lib.sh'))}
echo "driver=[\${DRIVER:-}]"; ls "$WORK"`
    // Without a geckodriver on this machine.
    const { out, code } = await new Promise((resolve) =>
      execFile('bash', ['-c', script], { env: { PATH: `${dirname(process.execPath)}:/usr/bin:/bin`, AIPM_E2E_WD_URL: env.AIPM_WD_URL, AIPM_E2E_WD_PROFILE: profile } }, (err, stdout, stderr) =>
        resolve({ out: stdout + stderr, code: err?.code ?? 0 }),
      ),
    )
    assert.equal(code, 0, out)
    assert.match(out, /Firefox on Windows/)
    assert.match(out, /driver=\[\]/, 'there is no driver of ours to stop at the end')
    assert.doesNotMatch(out, /^firefox$/m, 'a profile here is of no use there')
    const start = driver.calls.find((c) => c.path === '/session')
    assert.deepEqual(start.body.capabilities.alwaysMatch['moz:firefoxOptions'].args.slice(-2), ['-profile', profile])
  })
})

// A browser that puts the new words behind the old ones, as Chrome does when the page draws a field
// anew between emptying and typing: so many times, then it fills the field properly.
function fillWith(appends) {
  const root = mkdtempSync(join(tmpdir(), 'aipm-lib-'))
  try {
    mkdirSync(join(root, 'e2e/node_modules/.bin'), { recursive: true })
    const browser = join(root, 'e2e/node_modules/.bin/agent-browser')
    writeFileSync(join(root, 'field'), 'old')
    writeFileSync(join(root, 'left'), String(appends))
    writeFileSync(browser, `#!/usr/bin/env node
const fs = require('fs'), at = (f) => ${JSON.stringify(root)} + '/' + f, [, , , , what, a, b] = process.argv
const field = fs.readFileSync(at('field'), 'utf8'), left = Number(fs.readFileSync(at('left'), 'utf8'))
if (what === 'fill') {
  fs.writeFileSync(at('field'), left > 0 ? field + b : b)
  fs.writeFileSync(at('left'), String(left - 1))
}
if (what === 'eval') {
  const document = { querySelector: (css) => (css === '[data-testid="rule-text"]' ? { value: field } : null) }
  console.log(String(eval(a)))
}
`)
    chmodSync(browser, 0o755)
    const script = `ROOT=${JSON.stringify(root)}; BROWSER=chrome; SESSION=s; AIPM_E2E_BROWSER=chrome
. ${JSON.stringify(join(e2e, 'lib.sh'))} >/dev/null
ab fill '[data-testid="rule-text"]' 'new "words"' >/dev/null 2>&1
echo "fail=$fail"`
    const out = execFileSync('bash', ['-c', script], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'], env: { ...process.env, AGENT_BROWSER_EXECUTABLE_PATH: '/bin/true' } })
    return { field: readFileSync(join(root, 'field'), 'utf8'), failed: out.includes('fail=1') }
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
}

test('ab fill looks at what the field holds, and does it again', () => {
  assert.deepEqual(fillWith(0), { field: 'new "words"', failed: false })
  assert.deepEqual(fillWith(2), { field: 'new "words"', failed: false })
})

test('ab fill that does not succeed is a failure of the run, not something to go on with', () => {
  assert.equal(fillWith(99).failed, true)
})
