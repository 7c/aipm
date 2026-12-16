import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import favicon from "../../public/favicon.svg?raw";
import { AgentFace } from "./Bot";

const icon = new DOMParser().parseFromString(favicon, "image/svg+xml");

describe("the icon of the browser tab", () => {
  it("is a plain picture: well-formed, no scripts, nothing loaded from elsewhere", () => {
    expect(icon.querySelector("parsererror")).toBeNull();
    expect(icon.documentElement.tagName).toBe("svg");
    expect(icon.querySelector("script, foreignObject, image, use")).toBeNull();
    expect(favicon.replace("http://www.w3.org/2000/svg", "")).not.toMatch(/https?:|href|\son\w+=/);
  });

  it("is the robot of the app, asking", () => {
    const { container } = render(<AgentFace mood="asking" />);
    const parts = (root: ParentNode) =>
      [...root.querySelectorAll("rect")].map((r) => ["x", "y", "width", "height", "rx"].map((a) => r.getAttribute(a)).join(" "));
    expect(parts(icon)).toEqual(parts(container));
    expect(icon.querySelectorAll("circle").length).toBe(container.querySelectorAll("circle").length);
  });
});
