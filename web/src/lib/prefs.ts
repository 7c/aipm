import { useCallback, useEffect, useState } from "react";

function read(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function write(key: string, value: string | null) {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
  } catch {
    /* private mode: the preference just does not persist */
  }
}

/* ---- theme ---- */

export type ThemeChoice = "system" | "light" | "dark";
const THEME_KEY = "aipm.theme";

function applyTheme(choice: ThemeChoice) {
  const root = document.documentElement;
  if (choice === "system") delete root.dataset.theme;
  else root.dataset.theme = choice;
}

export function isThemeChoice(v: unknown): v is ThemeChoice {
  return v === "system" || v === "light" || v === "dark";
}

export function useTheme(): { theme: ThemeChoice; setTheme: (next: ThemeChoice) => void } {
  const [theme, setThemeState] = useState<ThemeChoice>(() => {
    const saved = read(THEME_KEY);
    return saved === "light" || saved === "dark" ? saved : "system";
  });
  useEffect(() => {
    applyTheme(theme);
    write(THEME_KEY, theme === "system" ? null : theme);
  }, [theme]);
  const setTheme = useCallback((next: ThemeChoice) => {
    if (isThemeChoice(next)) setThemeState(next);
  }, []);
  return { theme, setTheme };
}

/* ---- browser notifications for new decisions ---- */

const NOTIFY_KEY = "aipm.notify";

export function notificationsSupported(): boolean {
  return typeof window !== "undefined" && "Notification" in window;
}

export function notificationsEnabled(): boolean {
  return notificationsSupported() && Notification.permission === "granted" && read(NOTIFY_KEY) === "1";
}

export type NotifyState = "unsupported" | "off" | "on" | "blocked";

export function useNotifyToggle(): { state: NotifyState; toggle: () => Promise<void> } {
  const compute = (): NotifyState => {
    if (!notificationsSupported()) return "unsupported";
    if (Notification.permission === "denied") return "blocked";
    return notificationsEnabled() ? "on" : "off";
  };
  const [state, setState] = useState<NotifyState>(compute);
  const toggle = useCallback(async () => {
    if (!notificationsSupported()) return;
    if (notificationsEnabled()) {
      write(NOTIFY_KEY, null);
    } else {
      const permission =
        Notification.permission === "granted" ? "granted" : await Notification.requestPermission();
      if (permission === "granted") write(NOTIFY_KEY, "1");
    }
    setState(compute());
  }, []);
  return { state, toggle };
}
