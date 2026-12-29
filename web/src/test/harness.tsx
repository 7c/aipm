import type { ReactElement, ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { vi } from "vitest";
import { Toasts } from "../components/kit";

export function newQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } },
  });
}

/** Shows where the router is, so a test can assert a navigation. */
function Where() {
  const location = useLocation();
  return (
    <output data-testid="where" data-state={JSON.stringify(location.state)}>
      {location.pathname + location.search}
    </output>
  );
}

export function renderApp(
  ui: ReactElement,
  options: { route?: string; path?: string; client?: QueryClient; wrap?: (children: ReactNode) => ReactNode } = {},
) {
  const client = options.client ?? newQueryClient();
  const view = render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[options.route ?? "/"]}>
        <Where />
        <Routes>
          <Route path={options.path ?? "*"} element={options.wrap ? options.wrap(ui) : ui} />
          <Route path="*" element={null} />
        </Routes>
        {/* The app's Layout renders this region; without it a toast has no host and the library fails the run. */}
        <Toasts />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return { ...view, client };
}

export interface Call {
  method: string;
  path: string;
  search: URLSearchParams;
  body: unknown;
  /** The request may outlive the page (sent while it closes). */
  keepalive: boolean;
}

interface Answer {
  status?: number;
  json?: unknown;
}
type Reply = Answer | ((call: Call) => Answer | Promise<Answer>);

/** Rejects once the request is given up, as fetch does; a request without a signal never is. */
function givenUp(signal: AbortSignal | null): Promise<never> {
  return new Promise((_, reject) => {
    const fail = () => reject(signal!.reason);
    if (signal?.aborted) fail();
    else signal?.addEventListener("abort", fail);
  });
}

// A page that is taken down at the end of a test may still send something. Nobody is there to
// hear the reply: in the next test it would open a toast or change a page that is not its own.
let test = 0;
/** Called after every test: what is still asked from here on, or on its way, gets no reply. */
export function endReplies() {
  test++;
}

/**
 * Replace fetch with a table of `"METHOD /path"` replies. Returns the calls made, so a test
 * can assert what was sent. Unknown requests answer 404 with the API's error shape. A reply
 * can be a promise, for a request the server holds open; one that throws is a lost connection.
 */
export function mockApi(table: Record<string, Reply>): Call[] {
  const calls: Call[] = [];
  const mine = test;
  const answer = async (input: Request | string | URL, init?: RequestInit) => {
    const request = input instanceof Request ? input : new Request(String(input), init);
    const url = new URL(request.url);
    // A picture is sent as it is: the call says how much of it there was.
    const picture = request.headers.get("content-type")?.startsWith("application/octet-stream") ?? false;
    const text = request.method === "GET" || request.method === "HEAD" || picture ? "" : await request.text();
    const call: Call = {
      method: request.method,
      path: decodeURIComponent(url.pathname),
      search: url.searchParams,
      body: picture ? { bytes: (await request.arrayBuffer()).byteLength } : text ? JSON.parse(text) : undefined,
      keepalive: request.keepalive,
    };
    calls.push(call);
    const entry = table[`${call.method} ${call.path}`];
    const reply = typeof entry === "function" ? await Promise.race([entry(call), givenUp(request.signal)]) : entry;
    if (!reply) {
      return new Response(JSON.stringify({ error: { code: "not_found", message: `No mock for ${call.method} ${call.path}` } }), {
        status: 404,
        headers: { "Content-Type": "application/json" },
      });
    }
    const status = reply.status ?? 200;
    if (status === 204) return new Response(null, { status });
    return new Response(JSON.stringify(reply.json ?? {}), {
      status,
      headers: { "Content-Type": "application/json" },
    });
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: Request | string | URL, init?: RequestInit) => {
      const response = await answer(input, init).catch((lost: unknown) => ({ lost }));
      if (mine !== test) return new Promise<never>(() => {});
      if ("lost" in response) throw response.lost;
      return response;
    }),
  );
  return calls;
}

/**
 * Replaces BroadcastChannel with one whose messages arrive at once. `other(name)` is another tab
 * of this browser: what it heard, and a way to say something.
 */
export function mockChannels() {
  const open = new Set<FakeChannel>();
  class FakeChannel {
    onmessage: ((e: { data: unknown }) => void) | null = null;
    constructor(readonly name: string) {
      open.add(this);
    }
    postMessage(data: unknown) {
      for (const c of [...open]) if (c !== this && c.name === this.name) c.onmessage?.({ data: structuredClone(data) });
    }
    close() {
      open.delete(this);
    }
  }
  vi.stubGlobal("BroadcastChannel", FakeChannel);
  return {
    open,
    other(name: string) {
      const channel = new FakeChannel(name);
      const heard: unknown[] = [];
      channel.onmessage = (e) => heard.push(e.data);
      return { heard, say: (data: unknown) => channel.postMessage(data), channel };
    },
  };
}

/**
 * The amber an element and all in it are painted with, as class names. Amber means "you are
 * needed", so what says something else must come out empty.
 */
export function amberIn(root: Element): string[] {
  const found: string[] = [];
  for (const el of [root, ...root.querySelectorAll("*")]) {
    for (const paint of ["fill", "stroke"]) if (/--warn/.test(el.getAttribute(paint) ?? "")) found.push(`${paint}=${el.getAttribute(paint)}`);
    for (const c of el.classList) if (/(^|:)(bg|text|border|fill|stroke|ring|outline|card)-warn(-fill|-soft|-line)?$/.test(c)) found.push(c);
  }
  return found;
}
