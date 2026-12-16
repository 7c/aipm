import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { useMe, usePairings } from "./api/queries";
import { LiveProvider, useLiveState } from "./live";
import { mockApi, newQueryClient } from "./test/harness";

/** An EventSource the test closes by hand, as a browser does when the server answers 401. */
class RefusedSource {
  static all: RefusedSource[] = [];
  readyState = 0;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  constructor(readonly url: string) {
    RefusedSource.all.push(this);
  }
  private listeners = new Map<string, (e: { data: string }) => void>();
  addEventListener(type: string, fn: (e: { data: string }) => void) {
    this.listeners.set(type, fn);
  }
  send(type: string, data: string) {
    this.listeners.get(type)?.({ data });
  }
  close() {
    this.readyState = 2;
  }
  refuse() {
    this.readyState = 2;
    this.onerror?.();
  }
}

function Probe() {
  const me = useMe();
  return (
    <p>
      role {me.data?.role ?? "unknown"}, {useLiveState()}
    </p>
  );
}

describe("LiveProvider", () => {
  it("reads the requests to be let in again when the stream says that they changed, and nothing else", async () => {
    RefusedSource.all = [];
    vi.stubGlobal("EventSource", RefusedSource);
    const calls = mockApi({
      "GET /api/v1/me": { json: { auth_required: true, role: "human" } },
      "GET /api/v1/pairings": { json: [] },
    });
    function Requests() {
      return <p>requests {usePairings(true).data?.length ?? "unknown"}</p>;
    }
    render(
      <QueryClientProvider client={newQueryClient()}>
        <LiveProvider>
          <Requests />
        </LiveProvider>
      </QueryClientProvider>,
    );
    await screen.findByText("requests 0");
    await vi.waitFor(() => expect(RefusedSource.all).toHaveLength(1));
    const before = calls.length;

    RefusedSource.all[0].send("pairings", "{}");
    await vi.waitFor(() => expect(calls.length).toBeGreaterThan(before));
    expect(calls.slice(before).map((c) => c.path)).toEqual(["/api/v1/pairings"]);
  });

  it("asks who the browser is when the stream is refused, so an ended sign-in shows the sign-in page", async () => {
    RefusedSource.all = [];
    vi.stubGlobal("EventSource", RefusedSource);
    let signedIn = true;
    mockApi({ "GET /api/v1/me": () => ({ json: { auth_required: true, role: signedIn ? "human" : "none" } }) });

    render(
      <QueryClientProvider client={newQueryClient()}>
        <LiveProvider>
          <Probe />
        </LiveProvider>
      </QueryClientProvider>,
    );
    await screen.findByText(/role human/);
    await vi.waitFor(() => expect(RefusedSource.all).toHaveLength(1));

    // The session ends on the server (signed out elsewhere, expired, the admin token replaced).
    signedIn = false;
    RefusedSource.all[0].refuse();

    // Without asking again the page would say "offline" and retry forever.
    await screen.findByText(/role none/);
  });
});
