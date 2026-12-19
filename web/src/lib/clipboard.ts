/**
 * Puts text on the clipboard. Browsers allow their clipboard only on https and on this machine,
 * and may refuse it; then a selection is copied the old way. False when neither worked, so the
 * caller can show the text to copy by hand.
 */
export async function copyToClipboard(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return copySelection(text);
  }
}

/**
 * The old way: select the text in a field nobody sees and copy the selection. Selecting moves the
 * focus into that field, so it goes back where it was afterwards: a keyboard user keeps their place.
 */
function copySelection(text: string): boolean {
  const before = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const area = document.createElement("textarea");
  area.value = text;
  area.setAttribute("readonly", "");
  area.setAttribute("aria-hidden", "true");
  Object.assign(area.style, { position: "fixed", top: "0", left: "0", opacity: "0", pointerEvents: "none" });
  document.body.appendChild(area);
  try {
    area.focus({ preventScroll: true });
    area.select();
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    area.remove();
    before?.focus({ preventScroll: true });
  }
}
