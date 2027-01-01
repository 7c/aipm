import { useLocation, useSearchParams } from "react-router-dom";

/** What the quick find says with every place it leads to: that this is a new visit. */
export type Visit = { again?: number };

/** The state of a navigation that a hit was followed by: a new visit, also to the address that is shown. */
export function newVisit(): Visit {
  return { again: Date.now() };
}

/**
 * What a page that opens the thing its address names (`?open=F3`) is keyed by, so that it begins
 * anew when a hit of the search leads to it while it is shown: with another code, or with the
 * same one once more after the human closed it. Its own changes of the address (a filter, an
 * order) keep the visit and so the page: see useKeepVisit. Where the address names nothing to
 * open, a new visit is no reason to begin anew: what is opened and typed there stays.
 */
export function useOpenKey(): string {
  const [params] = useSearchParams();
  const visit = (useLocation().state as Visit | null)?.again;
  const code = (params.get("open") ?? "").toUpperCase();
  return code ? `${code}|${visit ?? ""}` : "";
}

/** How a page changes its own address without beginning anew: in place, as the same visit. */
export function useKeepVisit(): { replace: true; state: unknown } {
  return { replace: true, state: useLocation().state };
}
