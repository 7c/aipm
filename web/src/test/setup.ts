import { cleanup, configure } from "@testing-library/react";
import { afterEach, vi } from "vitest";
import { toast } from "../components/kit";
import { endReplies } from "./harness";

declare global {
  var __UI_SDK_STRICT__: boolean | undefined;
}
// Development warnings from the behaviour library fail the test that caused them.
globalThis.__UI_SDK_STRICT__ = true;

// Vitest's jsdom environment brings jsdom's AbortSignal, but Request stays Node's, and from Node 24 on
// it refuses a signal that is not Node's own. React Router hands one to every Request it makes, so every
// navigation failed. jsdom's event targets want jsdom's signal, so neither class can simply replace the
// other: the request is made without the signal and then shows the one it was given.
const NodeRequest = globalThis.Request;
globalThis.Request = class extends NodeRequest {
  constructor(input: RequestInfo | URL, init?: RequestInit) {
    super(input, { ...init, signal: undefined });
    if (init?.signal) Object.defineProperty(this, "signal", { value: init.signal });
  }
};

// jsdom's own time limit for a request runs by the real clock, also when a test moves the time on.
AbortSignal.timeout = (ms) => {
  const limit = new AbortController();
  setTimeout(() => limit.abort(new DOMException("signal timed out", "TimeoutError")), ms);
  return limit.signal;
};

// Node has a BroadcastChannel and jsdom has not. Without one a page is the only tab of its browser;
// a test about several tabs brings its own (mockChannels).
Reflect.deleteProperty(globalThis, "BroadcastChannel");

// waitFor and findBy give up after one second by default. On a busy machine (a backup or a virtual
// machine running, files in parallel) a correct page can take longer, and the suite failed at random.
// A passing test still finishes as soon as its condition holds.
configure({ asyncUtilTimeout: 3000 });

// jsdom has no top layer, layout or animations; these are the stubs the library's testing guide lists.
HTMLElement.prototype.showPopover = function () {};
HTMLElement.prototype.hidePopover = function () {};
Element.prototype.getAnimations = () => [];
Element.prototype.scrollIntoView = function () {};
Element.prototype.checkVisibility = () => true;
Element.prototype.getClientRects = () => [] as unknown as DOMRectList;
document.elementFromPoint = () => null;
document.elementsFromPoint = () => [];
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
};
document.head.append(
  Object.assign(document.createElement("style"), {
    textContent: "[popover] { display: block !important }",
  }),
);

afterEach(() => {
  endReplies();
  // Toasts live in one queue for the whole file; close them so the next test starts empty.
  toast.dismiss();
  cleanup();
  vi.unstubAllGlobals();
  delete document.documentElement.dataset.look;
  localStorage.clear();
  sessionStorage.clear();
});
