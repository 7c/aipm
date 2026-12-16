// A stand-in for the AIPM server, for working on the UI without the Go binary:
//   npm run build && npm run mock        -> http://127.0.0.1:7799 serves dist/ with canned data
//   AIPM_URL=http://127.0.0.1:7799 npm run dev   -> Vite dev server against the same data
// It answers the read endpoints the UI uses, accepts the human actions, and pushes one
// live event every few seconds so the stream indicator and the feeds can be seen working.
import { createServer } from "node:http";
import { readFile } from "node:fs/promises";
import { extname, join, normalize } from "node:path";
import { fileURLToPath } from "node:url";

const PORT = Number(process.env.PORT ?? 7799);
const DIST = join(fileURLToPath(new URL(".", import.meta.url)), "..", "dist");
const ago = (minutes) => new Date(Date.now() - minutes * 60_000).toISOString();

const session = (over) => ({
  id: "claude:3f9a1c2e-71aa", agent: "claude", native_id: "3f9a1c2e-71aa", project_id: "p1", project_handle: "0x995",
  cwd: "/opt/payments", host: "build1", user: "root", state: "working", state_since: ago(12), last_seen: ago(0.2),
  started_at: ago(190), ended_at: null, activity: "Writing the retry policy for webhook deliveries",
  attention_reason: null, model: "claude-fable-5-2", listening: false, resumable: false, ...over,
});

const item = (ref, title, status, over = {}) => ({
  id: `i-${over.path ?? ref}`, plan_id: "plan1", ref, path: ref, title, summary: "", status, note: null, depth: 1,
  position: 0, started_at: null, finished_at: null, status_since: ago(35), active_seconds: 0, waiting_seconds: 0,
  open_decisions: [], children: [], updated_at: ago(2), ...over,
});
const phase = (parent, ref, title, status, over = {}) =>
  item(ref, title, status, { path: `${parent}/${ref}`, depth: 2, ...over });

const s1 = session({});
const s2 = session({ id: "codex:0199a213-81c0", agent: "codex", native_id: "0199a213-81c0", project_id: "p2", project_handle: "0x3c1", cwd: "/opt/remote", host: "1.2.3.4", state: "idle", listening: true, activity: null, model: "gpt-5.2-codex", state_since: ago(41) });
const s3 = session({ id: "claude:9bbb0000-1111", native_id: "9bbb0000-1111", state: "ended", ended_at: ago(300), last_seen: ago(300), resumable: true, activity: null });
const s4 = session({ id: "claude:77aa0000-2222", native_id: "77aa0000-2222", project_id: null, project_handle: null, cwd: "/Users/mia/scratch/try-things", host: "macbook", user: "mia", state: "attention", attention_reason: "permission to run npm install", state_since: ago(6), activity: null });

const plan1 = {
  id: "plan1", project_id: "p1", project_handle: "0x995", code: "PL1", title: "Stripe migration",
  goal: "Move billing from the legacy Stripe integration to the current API without losing a single event.",
  status: "active", doc_version: 2, progress: { done: 2, total: 6 }, created_at: ago(2000), updated_at: ago(2),
  items: [
    item("M1", "Schema changes", "done", { summary: "New tables for customers and invoices.", active_seconds: 4200 }),
    item("M2", "Customer sync", "done", { active_seconds: 9600, waiting_seconds: 1500 }),
    item("M6", "Webhook handlers", "in_progress", {
      summary: "Receive, verify and process every Stripe event exactly once.", note: "Signature check is in; working on retries.",
      active_seconds: 1800, children: [
        phase("M6", "P1", "Signature check", "done", { active_seconds: 900 }),
        phase("M6", "P2", "Retry logic", "in_progress", { status_since: ago(12), active_seconds: 300 }),
        phase("M6", "P3", "Dead-letter queue", "todo"),
      ],
    }),
    item("M7", "Refund flow", "waiting_decision", { status_since: ago(41), open_decisions: ["D4"], summary: "Partial and full refunds through the new API." }),
    item("M8", "Cutover", "todo", { children: [phase("M8", "P1", "Freeze writes", "todo"), phase("M8", "P2", "Switch traffic", "todo")] }),
    item("M9", "Remove the legacy client", "skipped"),
  ],
};
const plan2 = { ...plan1, id: "plan2", code: "PL2", title: "Invoice PDF redesign", goal: "", status: "planned", doc_version: 0, progress: { done: 0, total: 2 }, items: [item("A1", "New template", "todo", { id: "i-A1", plan_id: "plan2" }), item("A2", "Localised totals", "review", { id: "i-A2", plan_id: "plan2" })] };

const d4 = {
  id: "d4", project_id: "p1", project_handle: "0x995", project_name: "payments-api", code: "D4",
  question: "Keep accepting Stripe v1 webhooks during the migration?",
  context: "We still receive **about 40 v1 events a day** from two old integrations.\n\n- Dropping v1 now removes a whole code path.\n- Keeping both means the retry logic has to handle two payload shapes.",
  options: [
    { key: "drop", label: "Drop v1 now", description: "Simplest; the two integrations must upgrade first.", recommended: true },
    { key: "keep", label: "Keep both until cutover", description: "Safer, about a day of extra work." },
  ],
  allow_text: true, blocking: true, status: "open", plan_id: "plan1", item_id: "i-M7", item_path: "M7", item_title: "Refund flow",
  asked_by: s1.id, answer_option: null, answer_text: null, answered_at: null, delivery: null, created_at: ago(41),
};
const d2 = { ...d4, id: "d2", code: "D2", project_id: "p2", project_handle: "0x3c1", project_name: "infra-remote", question: "Which Postgres major version should the new cluster run?", context: "", options: [], item_id: null, item_path: null, item_title: null, plan_id: null, asked_by: s2.id, created_at: ago(95) };
const d1 = { ...d4, id: "d1", code: "D1", question: "Run the customer sync in one pass or in batches?", context: "", status: "answered", item_id: null, item_path: null, item_title: null, options: [{ key: "batch", label: "Batches of 500" }, { key: "one", label: "One pass" }], answer_option: "batch", answer_text: "off-peak only", answered_at: ago(600), created_at: ago(640), delivery: { message_id: "m1", status: "acked", via: "waiter", session: s1.id, at: ago(599) } };

const messages = [
  { id: "m1", project_id: "p1", project_handle: "0x995", kind: "answer", decision_id: "d1", decision_code: "D1", item_path: null, body: "Batches of 500 – off-peak only", text: "[AIPM] The human answered decision D1 (Run the customer sync in one pass or in batches?): Batches of 500. Note: off-peak only.", target_session: s1.id, status: "acked", delivered_at: ago(599.5), delivered_via: "waiter", delivered_to: s1.id, acked_at: ago(599), attempts: [{ at: ago(599.5), mechanism: "waiter", session: s1.id, ok: true, detail: null }], created_at: ago(600) },
  { id: "m2", project_id: "p1", project_handle: "0x995", kind: "note", decision_id: null, decision_code: null, item_path: "M8", body: "Do the cutover on a Tuesday morning, never on a Friday.", text: "[AIPM] Note from the human about Cutover (M8): Do the cutover on a Tuesday morning, never on a Friday.", target_session: null, status: "queued", delivered_at: null, delivered_via: null, delivered_to: null, acked_at: null, attempts: [], created_at: ago(3) },
];

const project = (over) => ({
  id: "p1", handle: "0x995", name: "payments-api", location: "root@build1:/opt/payments", user: "root", host: "build1", path: "/opt/payments",
  description: "", archived: false, attention: "needs_you", progress: { done: 2, total: 6 }, now: "Webhook handlers (M6) › Retry logic (P2)",
  open_decisions: 1, waiting_since: ago(41), active_plan: { id: "plan1", code: "PL1", title: "Stripe migration", status: "active", progress: { done: 2, total: 6 } },
  plan_count: 2, sessions: [s1], last_activity_at: ago(2), created_at: ago(5000), updated_at: ago(2), ...over,
});
const projects = [
  project({}),
  project({ id: "p2", handle: "0x3c1", name: "infra-remote", location: "root@1.2.3.4:/opt/remote", host: "1.2.3.4", path: "/opt/remote", attention: "needs_you", progress: { done: 2, total: 9 }, now: null, waiting_since: ago(95), active_plan: { id: "plan9", code: "PL1", title: "Database upgrade", status: "active", progress: { done: 2, total: 9 } }, plan_count: 1, sessions: [s2], last_activity_at: ago(95) }),
  project({ id: "p3", handle: "0x7aa", name: "search", location: "mia@macbook:/Users/mia/code/search", attention: "working", progress: { done: 7, total: 8 }, now: "Query parser (M8)", open_decisions: 0, waiting_since: null, active_plan: { id: "plan7", code: "PL3", title: "Typo tolerance", status: "active", progress: { done: 7, total: 8 } }, sessions: [session({ id: "claude:aa110000", native_id: "aa110000", project_id: "p3", project_handle: "0x7aa", listening: false })], last_activity_at: ago(1) }),
  project({ id: "p4", handle: "0x0d2", name: "docs-site", location: "mia@macbook:/Users/mia/code/docs", attention: "done", progress: { done: 4, total: 4 }, now: null, open_decisions: 0, waiting_since: null, active_plan: { id: "plan4", code: "PL1", title: "Move to the new theme", status: "done", progress: { done: 4, total: 4 } }, sessions: [], last_activity_at: ago(3000) }),
  project({ id: "p5", handle: "0xb41", name: "mobile-app", location: "mia@macbook:/Users/mia/code/mobile", attention: "empty", progress: { done: 0, total: 0 }, now: null, open_decisions: 0, waiting_since: null, active_plan: null, plan_count: 0, sessions: [], last_activity_at: null }),
];

let seq = 40;
const event = (type, summary, over = {}) => ({ seq: ++seq, ts: new Date().toISOString(), type, project_id: "p1", project_handle: "0x995", plan_id: null, item_id: null, decision_id: null, session_id: s1.id, actor: s1.id, summary, data: {}, ...over });
const events = [
  { ...event("item.status", "Retry logic (P2) of Webhook handlers (M6) is now in progress"), ts: ago(12) },
  { ...event("decision.asked", "Asked D4: Keep accepting Stripe v1 webhooks during the migration?"), ts: ago(41) },
  { ...event("item.status", "Signature check (P1) of Webhook handlers (M6) is done"), ts: ago(50) },
  { ...event("message.acked", "Claude acknowledged the answer to D1"), ts: ago(599) },
  { ...event("decision.answered", "You answered D1: Batches of 500", { actor: "human" }), ts: ago(600) },
  { ...event("plan.created", "Plan Stripe migration (PL1) uploaded with 6 modules"), ts: ago(2000) },
].sort((a, b) => b.seq - a.seq);

const detail = { project: projects[0], plans: [plan1, plan2], decisions: [d4, d1], sessions: [s1, s3], messages };
const DOC = "# Stripe migration\n\nMove billing to the current Stripe API **without losing events**.\n\n## Modules\n\n| Ref | Module | Why |\n|---|---|---|\n| M1 | Schema changes | New tables first |\n| M6 | Webhook handlers | Exactly-once processing |\n\n## Risks\n\n- Duplicate events during cutover\n- Two payload shapes while v1 is alive\n\n```sh\nstripe listen --forward-to localhost:8080/webhooks\n```\n";

const TYPES = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".woff2": "font/woff2", ".json": "application/json" };
const streams = new Set();

function json(res, status, body) {
  res.writeHead(status, { "Content-Type": "application/json" });
  res.end(JSON.stringify(body));
}
async function body(req) {
  let text = "";
  for await (const chunk of req) text += chunk;
  return text ? JSON.parse(text) : {};
}

const server = createServer(async (req, res) => {
  const url = new URL(req.url, `http://${req.headers.host}`);
  const path = decodeURIComponent(url.pathname);
  const m = (re) => path.match(re);
  try {
    if (path === "/api/v1/events/stream") {
      res.writeHead(200, { "Content-Type": "text/event-stream", "Cache-Control": "no-cache", Connection: "keep-alive" });
      res.write(": hello\n\n");
      streams.add(res);
      req.on("close", () => streams.delete(res));
      return;
    }
    if (path === "/api/v1/health") return json(res, 200, { status: "ok", version: "mock", time: new Date().toISOString() });
    if (path === "/api/v1/overview") return json(res, 200, { projects, decisions: [d2, d4].filter((d) => d.status === "open"), untracked_sessions: [s4], last_seq: seq });
    if (path === "/api/v1/projects") return json(res, 200, url.searchParams.get("archived") === "true" ? [] : projects);
    if (path === "/api/v1/resolve") {
      const q = (url.searchParams.get("q") ?? "").toLowerCase();
      const all = [
        { kind: "project", address: "0x995", title: "payments-api", summary: "root@build1:/opt/payments", status: "needs_you", project_handle: "0x995", project_name: "payments-api", url: "/p/0x995" },
        { kind: "item", address: "0x995/M6/P2", title: "Retry logic", summary: null, status: "in_progress", project_handle: "0x995", project_name: "payments-api", url: "/p/0x995?plan=PL1&item=M6/P2" },
        { kind: "item", address: "0x995/M7", title: "Refund flow", summary: null, status: "waiting_decision", project_handle: "0x995", project_name: "payments-api", url: "/p/0x995?plan=PL1&item=M7" },
        { kind: "decision", address: "0x995/D4", title: d4.question, summary: null, status: "open", project_handle: "0x995", project_name: "payments-api", url: "/p/0x995/decisions?d=D4" },
        { kind: "plan", address: "0x995/PL1", title: "Stripe migration", summary: null, status: "active", project_handle: "0x995", project_name: "payments-api", url: "/p/0x995?plan=PL1" },
      ];
      const words = q.split(/[\s/]+/).filter(Boolean);
      return json(res, 200, { matches: all.filter((x) => words.every((w) => `${x.address} ${x.title}`.toLowerCase().includes(w))) });
    }
    if (path === "/api/v1/events") return json(res, 200, url.searchParams.get("before") ? [] : events);
    let hit;
    if ((hit = m(/^\/api\/v1\/projects\/([^/]+)$/))) {
      if (hit[1] !== "0x995" && hit[1] !== "p1") {
        const p = projects.find((x) => x.handle === hit[1]);
        if (!p) return json(res, 404, { error: { code: "not_found", message: `No project ${hit[1]}` } });
        return json(res, 200, { project: p, plans: [], decisions: [], sessions: p.sessions, messages: [] });
      }
      if (req.method === "GET") return json(res, 200, detail);
      if (req.method === "PATCH") return json(res, 200, Object.assign(projects[0], await body(req)));
      if (req.method === "DELETE") return res.writeHead(204).end();
    }
    if ((hit = m(/^\/api\/v1\/plans\/([^/]+)\/document$/))) {
      const version = Number(url.searchParams.get("version") ?? 2);
      return json(res, 200, { plan_id: hit[1], version, versions: [{ version: 1, created_at: ago(2000) }, { version: 2, created_at: ago(900) }], document: version === 1 ? "# Stripe migration\n\nFirst draft." : DOC });
    }
    if ((hit = m(/^\/api\/v1\/decisions\/([^/]+)\/answer$/)) && req.method === "POST") {
      const d = [d4, d2].find((x) => x.id === hit[1]);
      if (!d) return json(res, 404, { error: { code: "not_found", message: "No such decision" } });
      if (d.status !== "open") return json(res, 409, { error: { code: "conflict", message: "This decision was already answered." } });
      const answer = await body(req);
      Object.assign(d, { status: "answered", answer_option: answer.option ?? null, answer_text: answer.text ?? null, answered_at: new Date().toISOString(), delivery: { message_id: "m9", status: "queued", via: null, session: null, at: null } });
      if (d === d4) Object.assign(projects[0], { open_decisions: 0, waiting_since: null, attention: "working" });
      push(event("decision.answered", `You answered ${d.code}`, { actor: "human", decision_id: d.id, project_handle: d.project_handle }));
      return json(res, 200, d);
    }
    if (m(/^\/api\/v1\/projects\/[^/]+\/notes$/) && req.method === "POST") {
      const note = await body(req);
      const message = { ...messages[1], id: `m${Date.now()}`, body: note.body, item_path: note.item ?? null, created_at: new Date().toISOString() };
      messages.unshift(message);
      push(event("message.queued", "You sent a note to the agent", { actor: "human" }));
      return json(res, 201, message);
    }
    if (m(/^\/api\/v1\/sessions\/[^/]+\/wake$/) && req.method === "POST") return json(res, 202, { started: true, command: "claude -p --resume 9bbb0000-1111" });
    if (path.startsWith("/api/")) return json(res, 404, { error: { code: "not_found", message: `Mock has no ${req.method} ${path}` } });

    // Static files, with the single-page fallback the Go server also provides.
    const file = normalize(join(DIST, path === "/" ? "index.html" : path));
    if (!file.startsWith(DIST)) return res.writeHead(403).end();
    const type = TYPES[extname(file)];
    const data = await readFile(type ? file : join(DIST, "index.html")).catch(() => readFile(join(DIST, "index.html")));
    res.writeHead(200, { "Content-Type": type ?? TYPES[".html"] });
    res.end(data);
  } catch (err) {
    json(res, 500, { error: { code: "mock_error", message: String(err) } });
  }
});

function push(ev) {
  events.unshift(ev);
  for (const res of streams) res.write(`id: ${ev.seq}\nevent: aipm\ndata: ${JSON.stringify(ev)}\n\n`);
}
setInterval(() => {
  for (const res of streams) res.write(": keep-alive\n\n");
  if (streams.size > 0 && process.env.MOCK_QUIET !== "1") push(event("session.activity", "Claude is writing the retry policy for webhook deliveries"));
}, 8000);

server.listen(PORT, "127.0.0.1", () => console.log(`AIPM mock server on http://127.0.0.1:${PORT}`));
