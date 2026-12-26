import { useEffect } from "react";
import { act, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { toast } from "../components/kit";
import { amberIn, mockApi, renderApp } from "./harness";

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

describe("amberIn", () => {
  const box = (className: string) => {
    const el = document.createElement("div");
    el.innerHTML = `<i class="${className}"></i>`;
    return el;
  };

  it("finds the amber of an element, whatever it is on", () => {
    expect(amberIn(box("bg-warn-fill"))).toEqual(["bg-warn-fill"]);
    expect(amberIn(box("text-warn"))).toEqual(["text-warn"]);
    expect(amberIn(box("data-checked:bg-warn-soft"))).toEqual(["data-checked:bg-warn-soft"]);
  });

  it("finds it in what is drawn and in an outline", () => {
    const face = document.createElement("div");
    face.innerHTML = `<svg><circle fill="var(--warn-fill)"></circle><path stroke="var(--draw)"></path></svg>`;
    expect(amberIn(face)).toEqual(["fill=var(--warn-fill)"]);
    expect(amberIn(box("border border-warn-line"))).toEqual(["border-warn-line"]);
  });

  it("finds nothing in the other colours", () => {
    expect(amberIn(box("bg-panel text-bad border-line hover:bg-panel2"))).toEqual([]);
  });
});
