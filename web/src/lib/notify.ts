import { notificationsEnabled } from "./prefs";

/**
 * A browser notification, when the human turned alerts on. Pressing it brings the window
 * forward. Several tabs show the same one once, because they give it the same tag.
 */
export function notify(title: string, options: { body: string; tag: string; onPress?: () => void }) {
  if (!notificationsEnabled()) return;
  try {
    const n = new Notification(title, { body: options.body, tag: options.tag });
    n.onclick = () => {
      window.focus();
      options.onPress?.();
      n.close();
    };
  } catch {
    /* notifications are best effort */
  }
}
