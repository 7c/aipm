const MARK = "#login=";

/** A link that was followed and not used yet. */
let caught: string | null = null;

/**
 * Takes the secret of a one-time sign-in link (`aipm login` prints one) off the address, so
 * that it is not copied, bookmarked or kept in the history with the page.
 */
export function catchLoginLink() {
  const { hash, pathname, search } = window.location;
  if (!hash.startsWith(MARK)) return;
  caught = hash.slice(MARK.length);
  window.history.replaceState(window.history.state, "", pathname + search);
}

/** The secret of the link this page was opened with, once: whoever takes it uses it or drops it. */
export function takeLoginLink(): string | null {
  catchLoginLink();
  const secret = caught;
  caught = null;
  return secret || null;
}
