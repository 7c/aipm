/*
 * The server is one binary with this web UI inside. After an update it serves another UI, while a
 * tab that stays open goes on with the one it was loaded with. The server writes into every page
 * which build it belongs to, and says in /api/v1/health which one it has now.
 */

/** The build this page was loaded with. Null when nobody wrote it down, as on the Vite dev server. */
export function pageBuild(): string | null {
  return document.querySelector('meta[name="aipm-ui"]')?.getAttribute("content") || null;
}

export const page = { reload: () => window.location.reload() };
