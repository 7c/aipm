import type {
  AipmEvent,
  Decision,
  HouseRule,
  Item,
  Message,
  NewsItem,
  Pairing,
  Plan,
  Project,
  ProjectDetail,
  ResolveMatch,
  RulesStanding,
  Session,
  Todo,
  VaultAsk,
} from "../api/client";

const T0 = "2026-11-19T10:00:00Z";

export function makeSession(over: Partial<Session> = {}): Session {
  return {
    id: "claude:3f9a1c2e-0000",
    agent: "claude",
    native_id: "3f9a1c2e-0000",
    project_id: "p1",
    project_handle: "0x995",
    cwd: "/opt/payments",
    host: "build1",
    user: "root",
    state: "working",
    state_since: T0,
    last_seen: T0,
    started_at: T0,
    listening: false,
    resumable: false,
    ...over,
  };
}

export function makeProject(over: Partial<Project> = {}): Project {
  return {
    stacks: [],
    id: "p1",
    handle: "0x995",
    name: "payments-api",
    location: "root@build1:/opt/payments",
    user: "root",
    host: "build1",
    path: "/opt/payments",
    description: "",
    archived: false,
    attention: "working",
    presence: "in_progress",
    last_sign_at: T0,
    progress: { done: 5, total: 12 },
    now: "Webhook handlers (M6) › Retry logic (P2)",
    open_decisions: 0,
    waiting_since: null,
    active_plan: { id: "plan1", code: "PL1", title: "Stripe migration", status: "active", progress: { done: 5, total: 12 } },
    plan_count: 1,
    sessions: [],
    last_activity_at: T0,
    created_at: T0,
    updated_at: T0,
    ...over,
  };
}

export function makeItem(over: Partial<Item> = {}): Item {
  const ref = over.ref ?? "M1";
  return {
    id: `item-${over.path ?? ref}`,
    plan_id: "plan1",
    ref,
    path: ref,
    title: `Title of ${ref}`,
    summary: "",
    status: "todo",
    note: null,
    depth: 1,
    position: 0,
    started_at: null,
    finished_at: null,
    status_since: T0,
    active_seconds: 0,
    waiting_seconds: 0,
    open_decisions: [],
    children: [],
    updated_at: T0,
    ...over,
  };
}

export function makePlan(over: Partial<Plan> = {}): Plan {
  return {
    id: "plan1",
    project_id: "p1",
    project_handle: "0x995",
    code: "PL1",
    title: "Stripe migration",
    goal: "Move billing to the new Stripe API.",
    status: "active",
    doc_version: 0,
    progress: { done: 0, total: 0 },
    items: [],
    finished_at: null,
    archived_at: null,
    review_due: false,
    created_at: T0,
    updated_at: T0,
    ...over,
  };
}

export function makeDecision(over: Partial<Decision> = {}): Decision {
  return {
    id: "d4",
    project_id: "p1",
    project_handle: "0x995",
    project_name: "payments-api",
    code: "D4",
    version: 1,
    earlier: [],
    question: "Keep Stripe v1 webhooks?",
    context: "We still receive a few v1 events.",
    options: [
      { key: "drop", label: "Drop v1", description: "Simplest", recommended: true },
      { key: "keep", label: "Keep both" },
    ],
    allow_text: true,
    blocking: true,
    status: "open",
    plan_id: "plan1",
    item_id: null,
    item_path: null,
    item_title: null,
    asked_by: "claude:3f9a1c2e-0000",
    answer_option: null,
    answer_text: null,
    answered_at: null,
    delivery: null,
    created_at: T0,
    ...over,
  };
}

export function makeMessage(over: Partial<Message> = {}): Message {
  return {
    id: "m1",
    project_id: "p1",
    project_handle: "0x995",
    kind: "answer",
    decision_id: "d4",
    decision_code: "D4",
    item_path: null,
    body: "Drop v1",
    text: "[AIPM] Decision D4 answered: Drop v1",
    target_session: null,
    status: "queued",
    delivered_at: null,
    delivered_via: null,
    delivered_to: null,
    acked_at: null,
    attempts: [],
    created_at: T0,
    ...over,
  };
}

export function makeDetail(over: Partial<ProjectDetail> = {}): ProjectDetail {
  return {
    project: makeProject(),
    plans: [makePlan()],
    decisions: [],
    sessions: [],
    messages: [],
    ...over,
  };
}

export function makeEvent(over: Partial<AipmEvent> = {}): AipmEvent {
  return {
    seq: 1,
    ts: T0,
    type: "item.status",
    project_id: "p1",
    project_handle: "0x995",
    actor: "claude:3f9a1c2e-0000",
    summary: "Retry logic (P2) is now in progress",
    data: {},
    ...over,
  };
}

export function makeMatch(over: Partial<ResolveMatch> = {}): ResolveMatch {
  return {
    kind: "item",
    address: "0x995/M20/P8",
    title: "Retry logic",
    summary: null,
    status: "in_progress",
    project_handle: "0x995",
    project_name: "payments-api",
    url: "/p/0x995?plan=PL1&item=M20/P8",
    plan_code: "PL1",
    plan_title: "Stripe migration",
    plan_current: true,
    item_path: "M20/P8",
    parents: [{ ref: "M20", title: "Billing webhooks" }],
    ...over,
  };
}

/** A request to be let in, as the human's browser sees it. */
export function makePairing(over: Partial<Pairing> = {}): Pairing {
  return {
    id: "pair_1",
    kind: "agent",
    name: "macbook",
    address: "100.64.0.7",
    code: "WDJB-MJHT",
    state: "waiting",
    created_at: T0,
    expires_at: "2026-11-19T10:10:00Z",
    expires_in: 600,
    ...over,
  };
}

export function makeTodo(over: Partial<Todo> = {}): Todo {
  return {
    id: "t1",
    project_id: "p1",
    project_handle: "0x995",
    code: "T1",
    title: "Write the tests",
    notes: "",
    owner: "ai",
    state: "open",
    metadata: {},
    done_count: 0,
    listed: false,
    replies: [],
    created_by: "claude:3f9a1c2e-0000",
    created_at: "2026-11-19T09:00:00Z",
    updated_at: "2026-11-19T09:00:00Z",
    ...over,
  };
}

export function makeRule(over: Partial<HouseRule> = {}): HouseRule {
  return { code: "R1", title: "Commit after every tested step", text: "Small ones.\nSay why.", scope: { to: "everyone", values: [] }, changed_in: 1, ...over };
}

export function makeStanding(over: Partial<RulesStanding> = {}): RulesStanding {
  return { project: "0x995", name: "payments-api", kept: "board", state: "current", version: 3, rules: 2, sessions: 0, sessions_current: 0, ...over };
}

export function makeNews(over: Partial<NewsItem> = {}): NewsItem {
  const path = over.path ?? "M6/P2";
  return { plan_code: "PL2", plan_title: "Stripe migration", path, ref: path.split("/").at(-1)!, title: "Retry logic", status: "in_progress", added: false, questions: [], seq: 12, ...over };
}

/** What a project asked the vault for; a minute ago, unless it says otherwise. */
export function makeAsk(over: Partial<VaultAsk> = {}): VaultAsk {
  return {
    id: "req_1",
    code: "V3",
    project_id: "p1",
    project_handle: "0x995",
    project_name: "payments-api",
    service_name: "Main database",
    package_title: "Read the orders",
    gives: ["Read everything in shop"],
    hours: 4,
    reason: "Find the slow query",
    status: "waiting",
    needs_human: true,
    vault: "https://vault.example.com",
    asked_at: new Date(Date.now() - 60_000).toISOString(),
    ...over,
  };
}
