import { useSyncExternalStore } from "react";
import { onLookChange, pageLook, type Look } from "./themes";

/** The look the page is drawn in, for the few parts that are built differently and not only styled. */
export function useLook(): Look {
  return useSyncExternalStore(onLookChange, pageLook);
}

const WIDE = "(min-width: 1024px)";

function onWidth(tell: () => void): () => void {
  const query = window.matchMedia?.(WIDE);
  query?.addEventListener("change", tell);
  return () => query?.removeEventListener("change", tell);
}

/** Whether there is room for the bar with the projects beside the page. */
export function useWide(): boolean {
  return useSyncExternalStore(onWidth, () => window.matchMedia?.(WIDE).matches ?? true);
}

function onScroll(tell: () => void): () => void {
  window.addEventListener("scroll", tell, { passive: true });
  return () => window.removeEventListener("scroll", tell);
}

/** Whether the page is scrolled further down than this. */
export function useScrolled(by: number): boolean {
  return useSyncExternalStore(onScroll, () => window.scrollY > by);
}
