import { useMutation, useQueries, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { forgetUndo, offerUndo } from "../lib/undoTick";
import type { DismissReason } from "../lib/dismiss";
import { api, inTime, unwrap, type Pairing, type ProjectDetail, type Schemas, type VaultLink } from "./client";

export const keys = {
  overview: ["overview"] as const,
  board: ["board"] as const,
  heatmap: ["heatmap"] as const,
  projectAll: ["project"] as const,
  project: (handle: string) => ["project", handle] as const,
  eventsAll: ["events"] as const,
  events: (scope: string) => ["events", scope] as const,
  docAll: ["doc"] as const,
  doc: (planId: string, version?: number) => ["doc", planId, version ?? "latest"] as const,
  archived: ["projects", "archived"] as const,
  settings: ["settings"] as const,
  me: ["me"] as const,
  health: ["health"] as const,
  tokens: ["tokens"] as const,
  pairings: ["pairings"] as const,
  browsers: ["browsers"] as const,
  catchup: ["catchup"] as const,
  // Below "catchup": whatever is news in one is news in the other.
  unheeded: ["unheeded"] as const,
  news: (project: string) => ["catchup", "news", project] as const,
  rounds: ["rounds"] as const,
  // Below "rounds", so whatever refreshes the rounds refreshes this too.
  todoRounds: (project: string) => ["rounds", "todos", project] as const,
  sendoff: ["sendoff"] as const,
  saidBeforeAll: ["said-before"] as const,
  saidBefore: (handle: string) => ["said-before", handle] as const,
  // All about the house rules is below "rules", so that one event refreshes it.
  rules: ["rules"] as const,
  ruleList: ["rules", "list"] as const,
  ruleVersions: ["rules", "versions"] as const,
  ruleProjects: ["rules", "projects"] as const,
  ruleSuggestions: ["rules", "suggestions"] as const,
  projectRules: (handle: string) => ["rules", "project", handle] as const,
  // All about the vault is below "vault", so that one event refreshes it.
  security: ["security"] as const,
  feedback: ["feedback"] as const,
  securityTokens: ["security-tokens"] as const,
  versions: ["versions"] as const,
  search: ["search"] as const,
  vault: ["vault"] as const,
  vaultLink: ["vault", "link"] as const,
  projectVault: (handle: string) => ["vault", "project", handle] as const,
  decisionAll: ["decision"] as const,
  decision: (id: string) => ["decision", id] as const,
};

/** Who the browser is to this server, and whether the server asks for credentials at all. */
export function useMe() {
  return useQuery({
    queryKey: keys.me,
    queryFn: () => unwrap(api.GET("/api/v1/me")),
    staleTime: 60_000,
    retry: false,
  });
}

/**
 * Which build of the web UI the server has by now. Asked every few minutes while the tab is looked
 * at, when the human comes back to it, and (like everything) when the live stream is open again,
 * which is seconds after the server was restarted.
 */
export function useUiBuild(enabled: boolean) {
  return useQuery({
    queryKey: keys.health,
    queryFn: () => unwrap(api.GET("/api/v1/health")),
    select: (health) => health.ui_build ?? null,
    refetchInterval: 5 * 60_000,
    refetchOnWindowFocus: "always",
    enabled,
  });
}

/** The version of AIPM the server runs; nothing until it is known. */
export function useServerVersion() {
  return useQuery({
    queryKey: keys.health,
    queryFn: () => unwrap(api.GET("/api/v1/health")),
    select: (health) => health.version,
    retry: false,
  });
}

/** True while the app has to wait for the human to sign in (a server in remote mode). */
export function isLockedOut(me: Schemas["Me"] | undefined): boolean {
  return me?.auth_required === true && me.role !== "human";
}

/** This browser was let in: open the app, and load what it could not see before. */
function letIn(qc: QueryClient, me: Schemas["Me"]) {
  // Who asked to be let in before this browser was signed out is not who asks now.
  void qc.resetQueries({ queryKey: keys.pairings });
  qc.setQueryData(keys.me, me);
  void qc.invalidateQueries({ predicate: (q) => q.queryKey[0] !== "me" });
}

/**
 * Asks the server again who this browser is, and opens the app when it has been let in
 * meanwhile. Asked directly and not through the cache, where an answer from before the
 * sign-in may still be on its way.
 */
export async function openIfLetIn(qc: QueryClient, signal = inTime()): Promise<boolean> {
  const me = await unwrap(api.GET("/api/v1/me", { signal }));
  if (isLockedOut(me)) return false;
  await qc.cancelQueries({ queryKey: keys.me });
  letIn(qc, me);
  return true;
}

export function useSignIn() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (token: string) => unwrap(api.POST("/api/v1/login", { body: { token } })),
    onSuccess: (me) => letIn(qc, me),
  });
}

/** Ask for this browser to be signed in; somebody signed in approves it. */
export function askToSignIn() {
  return unwrap(api.POST("/api/v1/pairings", { body: { kind: "browser" } }));
}

/** How that request stands; the server holds the answer for up to `wait` seconds. Once it is
 * approved the answer brings the session cookie. */
export function collectSignIn(secret: string, wait: number, signal?: AbortSignal) {
  return unwrap(api.POST("/api/v1/pairings/collect", { body: { secret, wait }, signal }));
}

export function giveUpSignIn(secret: string) {
  return unwrap(api.POST("/api/v1/pairings/cancel", { body: { secret }, signal: inTime() }));
}

export function useSignOut() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => unwrap(api.POST("/api/v1/logout")),
    onSuccess: () => {
      qc.setQueryData<Schemas["Me"]>(keys.me, (old) => ({ auth_required: old?.auth_required ?? true, role: "none" }));
      // Nothing of the signed-in session stays in the browser's memory.
      qc.removeQueries({ predicate: (q) => q.queryKey[0] !== "me" });
    },
  });
}

/** Tokens for agents on other machines: list, make (the value comes back once), revoke. */
export function useTokens(enabled = true) {
  return useQuery({ queryKey: keys.tokens, queryFn: () => unwrap(api.GET("/api/v1/tokens")), retry: false, enabled });
}

export function useTokenActions() {
  const qc = useQueryClient();
  const refresh = () => void qc.invalidateQueries({ queryKey: keys.tokens });
  return {
    create: useMutation({
      mutationFn: (name: string) => unwrap(api.POST("/api/v1/tokens", { body: { name } })),
      onSuccess: refresh,
    }),
    revoke: useMutation({
      mutationFn: (id: string) => unwrap(api.DELETE("/api/v1/tokens/{token}", { params: { path: { token: id } } })),
      onSuccess: refresh,
    }),
  };
}

/** Browsers signed in as the human. */
export function useBrowsers(enabled: boolean) {
  return useQuery({ queryKey: keys.browsers, queryFn: () => unwrap(api.GET("/api/v1/browsers")), retry: false, enabled });
}

export function useSignOutBrowser() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => unwrap(api.DELETE("/api/v1/browsers/{browser}", { params: { path: { browser: id } } })),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.browsers }),
  });
}

/** Polling is only a safety net; the live stream invalidates these as events arrive. */
const FALLBACK_POLL = 30_000;

/**
 * Who asked to be let in during the last ten minutes, and what became of it. A request that
 * runs out is simply gone from the list and nothing announces that, so the list is read
 * again at that moment.
 */
export function usePairings(enabled: boolean) {
  const qc = useQueryClient();
  const unfinished = qc.getQueryData<Pairing[]>(keys.pairings)?.some((p) => p.state === "waiting" || p.state === "approved");
  return useQuery({
    queryKey: keys.pairings,
    queryFn: () => unwrap(api.GET("/api/v1/pairings")),
    refetchInterval: (q) => Math.min(FALLBACK_POLL, ...(q.state.data ?? []).map((p) => p.expires_in * 1000 + 500)),
    // The title of a hidden tab counts who waits, so the end of a request matters there too.
    refetchIntervalInBackground: unfinished ?? false,
    retry: false,
    enabled,
  });
}

/** Approve or refuse a request to be let in. */
export function useAnswerPairing() {
  const qc = useQueryClient();
  return useMutation({
    // Now or not at all: without this the answer of an offline browser waits for the network
    // and is sent later by itself, when nobody is looking at the code any more. The time limit
    // is for a connection that stalls while the browser believes to be online.
    networkMode: "always",
    mutationFn: ({ id, approve }: { id: string; approve: boolean }) => {
      const at = { params: { path: { pairing: id } }, signal: inTime() };
      return unwrap(approve ? api.POST("/api/v1/pairings/{pairing}/approve", at) : api.POST("/api/v1/pairings/{pairing}/refuse", at));
    },
    onSuccess: async (_, { id, approve }) => {
      // A list asked for before the answer must not bring the question back.
      await qc.cancelQueries({ queryKey: keys.pairings });
      qc.setQueryData<Pairing[]>(keys.pairings, (old) =>
        old?.map((p) => (p.id === id && p.state === "waiting" ? { ...p, state: approve ? "approved" : "refused" } : p)),
      );
    },
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.pairings }),
  });
}

export function useOverview() {
  return useQuery({
    queryKey: keys.overview,
    queryFn: () => unwrap(api.GET("/api/v1/overview")),
    refetchInterval: FALLBACK_POLL,
  });
}

/** The contract takes a list in one parameter, its entries separated by commas. */
const oneList = { array: { style: "form", explode: false } } as const;

/**
 * When agents were at work in each project, in the steps between these edges: those of this
 * browser's clock, as only it knows a day of 23 or 25 hours. The answer names the edges it counted.
 */
export function useHeatmap(stepMinutes: 60 | 360 | 1440, edges: string[]) {
  return useQuery({
    queryKey: [...keys.heatmap, stepMinutes, edges.join()],
    queryFn: () => unwrap(api.GET("/api/v1/heatmap", { params: { query: { step_minutes: stepMinutes, edges } }, querySerializer: oneList })),
    // The step that is going on fills up without an event.
    refetchInterval: 60_000,
    placeholderData: (was) => (was?.step_minutes === stepMinutes ? was : undefined),
  });
}

/** Which AIPM the agents on each machine ran on each of the days between these edges, and who is behind. */
export function useVersionMap(edges: string[]) {
  return useQuery({
    queryKey: [...keys.versions, edges.join()],
    queryFn: () => unwrap(api.GET("/api/v1/versions", { params: { query: { edges } }, querySerializer: oneList })),
    // A machine says what it runs with a hook call, which is no event of its own.
    refetchInterval: 60_000,
    placeholderData: (was) => was,
  });
}

/**
 * The human's search of everything on the board, in the search language. kinds and project choose
 * from what was found. Nothing is asked for less than two characters.
 */
export function useSearch(q: string, kinds: string, project: string, audit: boolean, limit?: number, enabled = true) {
  return useQuery({
    queryKey: [...keys.search, q, kinds, project, audit, limit ?? 0],
    queryFn: () =>
      unwrap(api.GET("/api/v1/search", { params: { query: { q, ...(kinds ? { kinds } : {}), ...(project ? { project } : {}), ...(audit ? { audit: true } : {}), ...(limit ? { limit } : {}) } } })),
    enabled: enabled && q.trim().length >= 2,
    // The hits of the search before stay while the next one runs, so the page does not blink.
    placeholderData: (was) => was,
    staleTime: 10_000,
    retry: false,
  });
}

/** Every project's current plan with its open decisions, for the board across projects. */
export function useBoard() {
  return useQuery({
    queryKey: keys.board,
    queryFn: () => unwrap(api.GET("/api/v1/board")),
    refetchInterval: FALLBACK_POLL,
  });
}

function projectQuery(handle: string) {
  return {
    queryKey: keys.project(handle),
    queryFn: () =>
      unwrap(api.GET("/api/v1/projects/{project}", { params: { path: { project: handle } } })),
    refetchInterval: FALLBACK_POLL,
  };
}

export function useProject(handle: string, options: { enabled?: boolean } = {}) {
  return useQuery({ ...projectQuery(handle), enabled: options.enabled ?? true });
}

/** Settings of the whole board, such as the global colour theme. */
export function useSettings() {
  return useQuery({
    queryKey: keys.settings,
    queryFn: () => unwrap(api.GET("/api/v1/settings")),
    staleTime: 60_000,
  });
}

export function usePatchSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: Schemas["SettingsPatch"]) => unwrap(api.PATCH("/api/v1/settings", { body: v })),
    onSuccess: (data) => qc.setQueryData(keys.settings, data),
  });
}

/** The vault this server passes requests on to, and how it is. Nobody tells AIPM when it is locked, so it is asked again. */
export function useVaultLink(enabled = true, every = 60_000) {
  return useQuery({
    queryKey: keys.vaultLink,
    queryFn: () => unwrap(api.GET("/api/v1/vault")),
    staleTime: Math.min(20_000, every),
    refetchInterval: every,
    enabled,
  });
}

export function useVaultActions() {
  const qc = useQueryClient();
  const onSuccess = (link: VaultLink) => {
    qc.setQueryData(keys.vaultLink, link);
    void qc.invalidateQueries({ queryKey: keys.overview });
  };
  return {
    connect: useMutation({ mutationFn: (body: Schemas["VaultConnect"]) => unwrap(api.PUT("/api/v1/vault", { body })), onSuccess }),
    disconnect: useMutation({ mutationFn: () => unwrap(api.DELETE("/api/v1/vault")), onSuccess }),
  };
}

/** What a project can ask the vault for, and what it asked for. */
export function useProjectVault(handle: string) {
  return useQuery({
    queryKey: keys.projectVault(handle),
    queryFn: () => unwrap(api.GET("/api/v1/projects/{project}/vault", { params: { path: { project: handle } } })),
    refetchInterval: 60_000,
  });
}

export function useEndAccess(handle: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (code: string) => unwrap(api.POST("/api/v1/projects/{project}/vault/asks/{ask}/end", { params: { path: { project: handle, ask: code } } })),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.vault }),
  });
}

export function useArchivedProjects(enabled: boolean) {
  return useQuery({
    queryKey: keys.archived,
    queryFn: () => unwrap(api.GET("/api/v1/projects", { params: { query: { archived: true } } })),
    enabled,
  });
}

export const EVENTS_PAGE = 200;

export function useEvents(project?: string) {
  return useQuery({
    queryKey: keys.events(project ?? "*"),
    queryFn: () =>
      unwrap(api.GET("/api/v1/events", { params: { query: { project, limit: EVENTS_PAGE } } })),
  });
}

export function fetchOlderEvents(project: string | undefined, before: number) {
  return unwrap(
    api.GET("/api/v1/events", { params: { query: { project, before, limit: EVENTS_PAGE } } }),
  );
}

export function usePlanDocument(planId: string | undefined, version?: number) {
  return useQuery({
    queryKey: keys.doc(planId ?? "", version),
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/plans/{plan}/document", {
          params: { path: { plan: planId! }, query: { version } },
        }),
      ),
    enabled: !!planId,
    retry: false,
  });
}

export function resolveQuery(q: string, project?: string) {
  return unwrap(api.GET("/api/v1/resolve", { params: { query: { q, project } } }));
}

function useRefreshAll() {
  const qc = useQueryClient();
  return () => {
    void qc.invalidateQueries({ queryKey: keys.overview });
    void qc.invalidateQueries({ queryKey: keys.projectAll });
    void qc.invalidateQueries({ queryKey: keys.rounds });
    void qc.invalidateQueries({ queryKey: keys.decisionAll });
    void qc.invalidateQueries({ queryKey: keys.sendoff });
    void qc.invalidateQueries({ queryKey: keys.saidBeforeAll });
  };
}

/**
 * Up next: what the human lined up for a project. Every change answers with the whole list,
 * which goes straight into the cached project so the page does not wait for a refetch.
 */
export function useQueueActions(handle: string) {
  const qc = useQueryClient();
  const refresh = useRefreshAll();
  const store = (queue: Schemas["Queue"]) => {
    qc.setQueryData<ProjectDetail>(keys.project(handle), (old) =>
      old ? { ...old, queue, project: { ...old.project, up_next: queue.entries.length } } : old,
    );
    refresh();
  };
  const project = { params: { path: { project: handle } } };
  return {
    add: useMutation({
      mutationFn: (v: { body: string; item?: string; plan?: string }) =>
        unwrap(api.POST("/api/v1/projects/{project}/queue", { ...project, body: v })),
      onSuccess: store,
    }),
    pause: useMutation({
      mutationFn: (paused: boolean) => unwrap(api.PATCH("/api/v1/projects/{project}/queue", { ...project, body: { paused } })),
      onSuccess: store,
    }),
    change: useMutation({
      mutationFn: (v: { id: string; body?: string; position?: number }) =>
        unwrap(api.PATCH("/api/v1/queue/{entry}", { params: { path: { entry: v.id } }, body: { body: v.body, position: v.position } })),
      onSuccess: store,
    }),
    remove: useMutation({
      mutationFn: (id: string) => unwrap(api.DELETE("/api/v1/queue/{entry}", { params: { path: { entry: id } } })),
      onSuccess: store,
    }),
  };
}

/** The project's todo list: add, change (or tick off with `done`), remove. */
export function useTodoActions(handle: string) {
  const refresh = useRefreshAll();
  // Puts a todo back as it was before the human ticked it off or closed it.
  const undo = useMutation({
    mutationFn: (id: string) => unwrap(api.POST("/api/v1/todos/{todo}/undo", { params: { path: { todo: id } } })),
    onSuccess: (todo) => {
      forgetUndo(todo.id);
      refresh();
    },
  });
  return {
    add: useMutation({
      mutationFn: (v: Schemas["TodoCreate"]) =>
        unwrap(api.POST("/api/v1/projects/{project}/todos", { params: { path: { project: handle } }, body: v })),
      onSuccess: refresh,
    }),
    change: useMutation({
      mutationFn: (v: { id: string } & Schemas["TodoPatch"]) => {
        const { id, ...body } = v;
        return unwrap(api.PATCH("/api/v1/todos/{todo}", { params: { path: { todo: id } }, body }));
      },
      onSuccess: (todo, v) => {
        refresh();
        // A tick or a close takes the row out of the list: say what it was, with a way back.
        if (v.done === true || v.not_needed === true) offerUndo(todo, (id) => undo.mutateAsync(id));
        else forgetUndo(todo.id);
      },
    }),
    undo,
    remove: useMutation({
      mutationFn: (id: string) => unwrap(api.DELETE("/api/v1/todos/{todo}", { params: { path: { todo: id } } })),
      onSuccess: refresh,
    }),
  };
}

/** The Security list: what agents found in things of third parties. Only the human reads it. */
export function useSecurity() {
  return useQuery({ queryKey: keys.security, queryFn: () => unwrap(api.GET("/api/v1/security")), refetchInterval: 60_000 });
}

/** What the human does with a finding: look at it, deal with it, ask its project about it. */
export function useSecurityActions() {
  const qc = useQueryClient();
  const put = (finding: Schemas["SecurityFinding"]) => {
    qc.setQueryData(keys.security, (old: Schemas["SecurityFinding"][] | undefined) => old?.map((x) => (x.id === finding.id ? finding : x)));
    // How many wait is counted in the frame.
    void qc.invalidateQueries({ queryKey: keys.overview });
  };
  return {
    change: useMutation({
      mutationFn: (v: { id: string } & Schemas["SecurityPatch"]) => {
        const { id, ...body } = v;
        return unwrap(api.PATCH("/api/v1/security/{finding}", { params: { path: { finding: id } }, body }));
      },
      onSuccess: put,
    }),
    ask: useMutation({
      mutationFn: (v: { id: string } & Schemas["SecurityQuestion"]) => {
        const { id, ...body } = v;
        return unwrap(api.POST("/api/v1/security/{finding}/questions", { params: { path: { finding: id } }, body }));
      },
      onSuccess: put,
    }),
    // Tags: a word or two on a finding, for how far its checking is.
    tag: useMutation({
      mutationFn: (v: { id: string; tag: string }) => unwrap(api.PUT("/api/v1/security/{finding}/tags/{tag}", { params: { path: { finding: v.id, tag: v.tag } } })),
      onSuccess: put,
    }),
    untag: useMutation({
      mutationFn: (v: { id: string; tag: string }) => unwrap(api.DELETE("/api/v1/security/{finding}/tags/{tag}", { params: { path: { finding: v.id, tag: v.tag } } })),
      onSuccess: put,
    }),
    // The human's own notes on a finding. They go to no agent.
    note: useMutation({
      mutationFn: (v: { id: string; text: string }) => unwrap(api.POST("/api/v1/security/{finding}/notes", { params: { path: { finding: v.id } }, body: { text: v.text } })),
      onSuccess: put,
    }),
    changeNote: useMutation({
      mutationFn: (v: { id: string; note: string; text: string }) =>
        unwrap(api.PATCH("/api/v1/security/{finding}/notes/{note}", { params: { path: { finding: v.id, note: v.note } }, body: { text: v.text } })),
      onSuccess: put,
    }),
    removeNote: useMutation({
      mutationFn: (v: { id: string; note: string }) => unwrap(api.DELETE("/api/v1/security/{finding}/notes/{note}", { params: { path: { finding: v.id, note: v.note } } })),
      onSuccess: put,
    }),
  };
}

/** The Feedback page: what agents would improve in the things their projects use. The human reads all of it. */
export function useFeedback() {
  return useQuery({ queryKey: keys.feedback, queryFn: () => unwrap(api.GET("/api/v1/feedback")), refetchInterval: 60_000 });
}

/** What the human does with a feedback: look at it, say how it stands, label it, write on it, ask its agents, remove it. */
export function useFeedbackActions() {
  const qc = useQueryClient();
  type Feedback = Schemas["Feedback"];
  const put = (feedback: Feedback) => {
    qc.setQueryData(keys.feedback, (old: Feedback[] | undefined) => old?.map((x) => (x.id === feedback.id ? feedback : x)));
    // How much is new is counted in the frame.
    void qc.invalidateQueries({ queryKey: keys.overview });
  };
  return {
    change: useMutation({
      mutationFn: (v: { id: string } & Schemas["FeedbackVerdict"]) => {
        const { id, ...body } = v;
        return unwrap(api.PATCH("/api/v1/feedback/{feedback}", { params: { path: { feedback: id } }, body }));
      },
      onSuccess: put,
    }),
    say: useMutation({
      mutationFn: (v: { id: string } & Schemas["FeedbackSay"]) => {
        const { id, ...body } = v;
        return unwrap(api.POST("/api/v1/feedback/{feedback}/words", { params: { path: { feedback: id } }, body }));
      },
      onSuccess: put,
    }),
    remove: useMutation({
      mutationFn: async (id: string) => {
        await unwrap(api.DELETE("/api/v1/feedback/{feedback}", { params: { path: { feedback: id } } }));
        return id;
      },
      onSuccess: (id) => {
        qc.setQueryData(keys.feedback, (old: Feedback[] | undefined) => old?.filter((x) => x.id !== id));
        void qc.invalidateQueries({ queryKey: keys.overview });
      },
    }),
  };
}

/** The tokens for the Security list, each with its value: the human sees one again after it was made. */
export function useSecurityTokens() {
  // Not kept longer than the page that shows them: they are credentials.
  return useQuery({ queryKey: keys.securityTokens, queryFn: () => unwrap(api.GET("/api/v1/security-tokens")), gcTime: 0, refetchInterval: 60_000 });
}

/** What the human does with the tokens for the Security list: make, change, switch off and on, remove. */
export function useSecurityTokenActions() {
  const qc = useQueryClient();
  type Token = Schemas["SecurityToken"];
  const put = (token: Token) =>
    qc.setQueryData(keys.securityTokens, (old: Token[] | undefined) => (old?.some((x) => x.id === token.id) ? old.map((x) => (x.id === token.id ? token : x)) : [token, ...(old ?? [])]));
  return {
    create: useMutation({ mutationFn: (body: Schemas["SecurityTokenCreate"]) => unwrap(api.POST("/api/v1/security-tokens", { body })), onSuccess: put }),
    change: useMutation({
      mutationFn: (v: { id: string } & Schemas["SecurityTokenPatch"]) => {
        const { id, ...body } = v;
        return unwrap(api.PATCH("/api/v1/security-tokens/{token}", { params: { path: { token: id } }, body }));
      },
      onSuccess: put,
    }),
    remove: useMutation({
      mutationFn: async (id: string) => {
        await unwrap(api.DELETE("/api/v1/security-tokens/{token}", { params: { path: { token: id } } }));
        return id;
      },
      onSuccess: (id) => qc.setQueryData(keys.securityTokens, (old: Token[] | undefined) => old?.filter((x) => x.id !== id)),
    }),
  };
}

/** What changed in each project since the human last said they were caught up. */
export function useCatchup() {
  return useQuery({
    queryKey: keys.catchup,
    queryFn: () => unwrap(api.GET("/api/v1/catchup")),
    refetchInterval: FALLBACK_POLL,
    retry: false,
  });
}

export function useMarkCaughtUp(project?: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (seq: number | undefined) => unwrap(api.POST("/api/v1/catchup/mark", { body: { seq, project } })),
    onSuccess: (data) => {
      qc.setQueryData(keys.catchup, data);
      // The news of each project, that is; the catch-up itself has just come.
      return qc.invalidateQueries({ queryKey: ["catchup", "news"] });
    },
  });
}

/** What agents changed in one project since the human last said they are caught up with it. */
export function useProjectNews(project: string) {
  return useQuery({
    queryKey: keys.news(project),
    queryFn: () => unwrap(api.GET("/api/v1/projects/{project}/news", { params: { path: { project } } })),
    refetchInterval: FALLBACK_POLL,
    retry: false,
  });
}

/** What the human said that an agent has not acknowledged, though it went on. */
export function useUnheeded() {
  return useQuery({
    queryKey: keys.unheeded,
    queryFn: () => unwrap(api.GET("/api/v1/unheeded")),
    // Time alone makes a message late, without any event.
    refetchInterval: 60_000,
    retry: false,
  });
}

/** Send such a message once more, or let it be. */
export function useSettleUnheeded() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, action }: { id: string; action: "send_again" | "let_be" }) =>
      unwrap(api.POST("/api/v1/messages/{message}/unheeded", { params: { path: { message: id } }, body: { action } })),
    onSuccess: () => {
      for (const key of [keys.unheeded, keys.projectAll, keys.decisionAll]) void qc.invalidateQueries({ queryKey: key });
    },
  });
}

/** The human's word on work in review: it is done, or it goes back with what is missing. */
export function useReviewItem() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, accept, note }: { id: string; accept: boolean; note?: string }) =>
      unwrap(api.POST("/api/v1/items/{item}/review", { params: { path: { item: id } }, body: { accept, note } })),
    onSuccess: () => {
      for (const key of [keys.projectAll, keys.rounds, keys.overview, keys.board]) void qc.invalidateQueries({ queryKey: key });
    },
  });
}

/** Everything that needs the human, in the order to go through it. */
export function useRounds(enabled = true) {
  return useQuery({
    queryKey: keys.rounds,
    queryFn: () => unwrap(api.GET("/api/v1/rounds")),
    refetchInterval: FALLBACK_POLL,
    retry: false,
    enabled,
  });
}

/** Every open todo for the human, of one project or of all, in the order to go through them. */
export function useTodoRounds(project: string, enabled: boolean) {
  return useQuery({
    queryKey: keys.todoRounds(project),
    queryFn: () => unwrap(api.GET("/api/v1/rounds/todos", { params: { query: { project: project || undefined } } })),
    refetchInterval: FALLBACK_POLL,
    retry: false,
    enabled,
  });
}

/** Before the human leaves: what will stop each project's agent, and their earlier instructions. */
export function useSendoff() {
  return useQuery({
    queryKey: keys.sendoff,
    queryFn: () => unwrap(api.GET("/api/v1/sendoff")),
    refetchInterval: FALLBACK_POLL,
    retry: false,
  });
}

/** The human's own earlier instructions, those said in this project first (human only). */
export function useSaidBefore(handle: string, enabled: boolean) {
  return useQuery({
    queryKey: keys.saidBefore(handle),
    queryFn: () => unwrap(api.GET("/api/v1/said-before", { params: { query: { project: handle } } })),
    enabled: enabled && handle !== "",
    staleTime: 30_000,
    retry: false,
  });
}

/** Line one instruction up in several projects at once. */
export function useSendOff() {
  const qc = useQueryClient();
  const refresh = useRefreshAll();
  return useMutation({
    mutationFn: (v: Schemas["SendoffCreate"]) => unwrap(api.POST("/api/v1/sendoff", { body: v })),
    onSuccess: () => {
      refresh();
      void qc.invalidateQueries({ queryKey: keys.catchup });
    },
  });
}

export function useSnoozeDecision() {
  const refresh = useRefreshAll();
  return useMutation({
    mutationFn: (v: { id: string; minutes?: number }) =>
      unwrap(
        api.POST("/api/v1/decisions/{decision}/snooze", {
          params: { path: { decision: v.id } },
          body: { minutes: v.minutes ?? 60 },
        }),
      ),
    onSuccess: refresh,
  });
}

/** Decisions by id, kept fresh while an answer is on its way to the agent. */
export function useDecisionsById(ids: string[]) {
  return useQueries({
    queries: ids.map((id) => ({
      queryKey: keys.decision(id),
      queryFn: () => unwrap(api.GET("/api/v1/decisions/{decision}", { params: { path: { decision: id } } })),
      refetchInterval: 5_000,
      retry: false,
    })),
    combine: (results) => new Map(results.flatMap((r) => (r.data ? [[r.data.id, r.data] as const] : []))),
  });
}

export function useAnswerDecision() {
  const refresh = useRefreshAll();
  return useMutation({
    // With the version that was on the screen: an answer is to the words that were read.
    mutationFn: (v: { id: string; option?: string; text?: string; version?: number; pictures?: string[] }) =>
      unwrap(
        api.POST("/api/v1/decisions/{decision}/answer", {
          params: { path: { decision: v.id } },
          body: { option: v.option, text: v.text, version: v.version, ...(v.pictures?.length ? { pictures: v.pictures } : {}) },
        }),
      ),
    onSuccess: refresh,
    // Refused because the question was revised meanwhile: show the version that is there now.
    onError: refresh,
  });
}

/** Sends an open question back to the agent with what the human wants to know first, instead of an answer. */
export function useAskRevision() {
  const refresh = useRefreshAll();
  return useMutation({
    mutationFn: (v: { id: string; text: string; pictures?: string[] }) =>
      unwrap(
        api.POST("/api/v1/decisions/{decision}/revision", {
          params: { path: { decision: v.id } },
          body: { text: v.text, ...(v.pictures?.length ? { pictures: v.pictures } : {}) },
        }),
      ),
    onSuccess: refresh,
  });
}

/** Closes open questions without an answer here; the agents are told why. */
export function useDismissDecisions() {
  const refresh = useRefreshAll();
  return useMutation({
    mutationFn: (v: { ids: string[]; reason: DismissReason; note?: string }) =>
      unwrap(api.POST("/api/v1/decisions/dismiss", { body: { decisions: v.ids, reason: v.reason, note: v.note } })),
    onSuccess: refresh,
  });
}

export function useCreateNote(handle: string) {
  const refresh = useRefreshAll();
  return useMutation({
    mutationFn: (v: { body: string; item?: string; plan?: string; target_session?: string; pictures?: string[] }) =>
      unwrap(
        api.POST("/api/v1/projects/{project}/notes", {
          params: { path: { project: handle } },
          body: v,
        }),
      ),
    onSuccess: refresh,
  });
}

export function useWakeSession() {
  const refresh = useRefreshAll();
  return useMutation({
    mutationFn: (sessionId: string) =>
      unwrap(
        api.POST("/api/v1/sessions/{session}/wake", { params: { path: { session: sessionId } } }),
      ),
    onSuccess: refresh,
  });
}

export function usePatchProject(handle: string) {
  const qc = useQueryClient();
  const refresh = useRefreshAll();
  return useMutation({
    mutationFn: (v: {
      name?: string;
      description?: string;
      archived?: boolean;
      theme?: string;
      stacks?: string[];
      standing_answer?: Schemas["StandingAnswerPatch"];
      servers?: Schemas["ServerWatchPatch"];
    }) =>
      unwrap(
        api.PATCH("/api/v1/projects/{project}", { params: { path: { project: handle } }, body: v }),
      ),
    onSuccess: () => {
      refresh();
      void qc.invalidateQueries({ queryKey: keys.archived });
    },
  });
}

/** Archive a finished plan, or restore an archived one. */
export function useArchivePlan() {
  const refresh = useRefreshAll();
  return useMutation({
    mutationFn: (v: { planId: string; archived: boolean }) =>
      unwrap(api.PATCH("/api/v1/plans/{plan}", { params: { path: { plan: v.planId } }, body: { archived: v.archived } })),
    onSuccess: () => refresh(),
  });
}

/** Another name for a project. Only people read it; everything finds the project by its id or handle. */
export function useRenameProject(handle: string) {
  const qc = useQueryClient();
  const refresh = useRefreshAll();
  return useMutation({
    mutationFn: (name: string) =>
      unwrap(api.POST("/api/v1/projects/{project}/rename", { params: { path: { project: handle } }, body: { name } })),
    onSuccess: (project) => {
      // The page shows the new name without waiting for the refetch.
      qc.setQueryData<ProjectDetail>(keys.project(handle), (old) => old && { ...old, project: { ...old.project, name: project.name } });
      refresh();
      void qc.invalidateQueries({ queryKey: keys.archived });
    },
  });
}

export function useDeleteProject(handle: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      unwrap(api.DELETE("/api/v1/projects/{project}", { params: { path: { project: handle } } })),
    onSuccess: () => {
      qc.removeQueries({ queryKey: keys.project(handle) });
      void qc.invalidateQueries({ queryKey: keys.overview });
      void qc.invalidateQueries({ queryKey: keys.archived });
    },
  });
}

/** The house rules as they are now. */
export function useRules() {
  return useQuery({ queryKey: keys.ruleList, queryFn: () => unwrap(api.GET("/api/v1/rules")), retry: false });
}

export function useRuleVersions(enabled: boolean) {
  return useQuery({ queryKey: keys.ruleVersions, queryFn: () => unwrap(api.GET("/api/v1/rules/versions")), retry: false, enabled });
}

/** Where every project stands with the rules, those that are behind first. */
export function useRuleProjects(enabled: boolean) {
  return useQuery({ queryKey: keys.ruleProjects, queryFn: () => unwrap(api.GET("/api/v1/rules/projects")), retry: false, enabled });
}

/** What the human told several projects and could be a rule (human only). */
export function useRuleSuggestions() {
  return useQuery({ queryKey: keys.ruleSuggestions, queryFn: () => unwrap(api.GET("/api/v1/rules/suggestions")), retry: false });
}

/** The whole list and the version it was made from. */
export type RulesToSave = Omit<Schemas["HouseRulesSave"], "dry_run">;

/** What saving this list would do: whom it reaches, and what does not belong in it. Nothing is saved. */
export function useRulesPreview(list: RulesToSave | null) {
  return useQuery({
    queryKey: ["rules-preview", list],
    queryFn: () => unwrap(api.PUT("/api/v1/rules", { body: { ...list!, dry_run: true } })),
    enabled: list !== null,
    // What was known a moment ago stays while the next letters are typed.
    placeholderData: (old) => old,
    retry: false,
  });
}

export function useRuleActions() {
  const qc = useQueryClient();
  const refresh = () => qc.invalidateQueries({ queryKey: keys.rules });
  const saved = (data: Schemas["HouseRulesSaved"]) => {
    qc.setQueryData(keys.ruleList, data.house_rules);
    void refresh();
  };
  return {
    save: useMutation({
      mutationFn: (v: RulesToSave) => unwrap(api.PUT("/api/v1/rules", { body: v as Schemas["HouseRulesSave"] })),
      onSuccess: saved,
      // Most often somebody saved another version meanwhile: that is the one to look at then.
      onError: () => void refresh(),
    }),
    restore: useMutation({
      mutationFn: (version: number) => unwrap(api.POST("/api/v1/rules/versions/{version}/restore", { params: { path: { version } } })),
      onSuccess: saved,
    }),
    tell: useMutation({
      mutationFn: (projects?: string[]) => unwrap(api.POST("/api/v1/rules/tell", { body: projects ? { projects } : {} })),
      onSuccess: () => void refresh(),
    }),
    dismiss: useMutation({
      mutationFn: (suggestion: string) =>
        unwrap(api.POST("/api/v1/rules/suggestions/{suggestion}/dismiss", { params: { path: { suggestion } } })),
      onSettled: () => void qc.invalidateQueries({ queryKey: keys.ruleSuggestions }),
    }),
  };
}

/** The house rules as they hold in one project. */
export function useProjectRules(handle: string) {
  return useQuery({
    queryKey: keys.projectRules(handle),
    queryFn: () => unwrap(api.GET("/api/v1/projects/{project}/rules", { params: { path: { project: handle } } })),
    retry: false,
  });
}

export function usePatchProjectRules(handle: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: Schemas["ProjectRulesPatch"]) =>
      unwrap(api.PATCH("/api/v1/projects/{project}/rules", { params: { path: { project: handle } }, body: v })),
    onSuccess: (data) => {
      qc.setQueryData(keys.projectRules(handle), data);
      void qc.invalidateQueries({ queryKey: keys.ruleProjects });
    },
  });
}
