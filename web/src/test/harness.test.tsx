import { useEffect } from "react";
import { act, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { toast } from "../components/kit";
import { mockApi, renderApp } from "./harness";

describe("renderApp", () => {
  it("renders the toast region the app renders, so a toast in a test has a host", async () => {
    renderApp(<p>page</p>);

    act(() => {
      toast.success("Saved", { description: "It is on its way." });
    });

    expect(await screen.findByText("Saved")).toBeTruthy();
  });

  it("starts every test without the toasts of the test before", () => {
    renderApp(<p>page</p>);

    expect(screen.queryByText("Saved")).toBeNull();
  });
});

// Rounds sends an answer that still waits when its page goes. The reply used to arrive in the next
// test, where its toast had no host, and the run failed whenever the machine was slow enough.
describe("a request that outlives its test", () => {
  let heard = "nothing";

  it("is sent while the page is taken down", () => {
    const calls = mockApi({ "POST /api/v1/late": { status: 204 } });
    function Page() {
      useEffect(() => () => void fetch("http://localhost/api/v1/late", { method: "POST" }).then(() => (heard = "a reply")), []);
      return null;
    }
    renderApp(<Page />);
    expect(calls).toEqual([]);
  });

  it("is not answered into the next one", async () => {
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(heard).toBe("nothing");
  });
});
