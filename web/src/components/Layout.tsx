import { useEffect, useMemo, useRef, useState } from "react";
import { Outlet, useMatch, useNavigate } from "react-router-dom";
import { Dialog } from "@ui-sdk/react/dialog";
import { isLockedOut, useMe, useOverview, usePairings, usePatchSettings, useSettings, useSignOut } from "../api/queries";
import { SignIn } from "../pages/SignIn";
import { dropAsked } from "../lib/askIn";
import { takeLoginLink } from "../lib/loginLink";
import { useLook } from "../lib/look";
import { useNotifyToggle, useTheme, type ThemeChoice } from "../lib/prefs";
import { needsFirst, needsOf, sortProjects } from "../lib/projects";
import { focusPage } from "../lib/onTop";
import { openOtherTabs } from "../lib/tabs";
import { applyPageTheme, isLook, isThemeName, pageLook, rememberThemes } from "../lib/themes";
import { NAVIGATE_EVENT, useLiveState } from "../live";
import { Frame } from "./Frame";
import type { FrameProps } from "./frameParts";
import { ConfirmHost, Toasts } from "./kit";
import { Palette } from "./Palette";
import { UpdateNotice } from "./UpdateNotice";

/**
 * The frame of the app. When the server asks who the browser is (remote mode) and the human
 * has not signed in, the sign-in page takes its place and nothing else is requested.
 */
export function Layout() {
  const me = useMe();
  const inside = me.data !== undefined && !isLockedOut(me.data);
  // The app asks who wants to be let in only after this page took its own request back, and so
  // did the other tabs: it would otherwise open with a card about this very browser.
  const [tookBack, setTookBack] = useState(false);
  useEffect(() => {
    if (!inside) return;
    let here = true;
    // Signed in: a request to be signed in is of no use any more, and neither is a sign-in link
    // that is followed here. The link is not used up, it may be meant for another browser.
    void dropAsked()
      .then(openOtherTabs)
      .then(() => here && setTookBack(true));
    const drop = () => void takeLoginLink();
    drop();
    window.addEventListener("hashchange", drop);
    return () => {
      here = false;
      setTookBack(false);
      window.removeEventListener("hashchange", drop);
    };
  }, [inside]);
  if (me.isPending) return null;
  if (isLockedOut(me.data)) return <SignIn />;
  return <Shell remote={me.data?.auth_required === true} listRequests={tookBack} />;
}

function Shell({ remote, listRequests }: { remote: boolean; listRequests: boolean }) {
  const navigate = useNavigate();
  const signOut = useSignOut();
  const live = useLiveState();
  const overview = useOverview();
  const { theme, setTheme } = useTheme();
  const notify = useNotifyToggle();
  const [paletteOpen, setPaletteOpen] = useState(false);
  // Counts openings, so the palette starts fresh each time: no leftover text or half-done step.
  const [paletteRun, setPaletteRun] = useState(0);

  // Colours: the global theme, unless the project being looked at has one of its own. The
  // whole page takes the project's colours, so it is recognised at a glance.
  const settings = useSettings();
  const patchSettings = usePatchSettings();
  const here = useMatch("/p/:handle/*")?.params.handle;
  const globalTheme = settings.data?.theme;
  const chosenLook = settings.data?.look;
  const look = useLook();
  const projects = overview.data?.projects;
  const projectTheme = projects?.find((p) => p.handle === here)?.theme ?? null;
  useEffect(() => {
    const next = isLook(chosenLook) ? chosenLook : pageLook();
    if (here && isThemeName(projectTheme)) applyPageTheme(projectTheme, next, here);
    else if (globalTheme) applyPageTheme(globalTheme, next);
  }, [here, projectTheme, globalTheme, chosenLook]);
  useEffect(() => {
    if (globalTheme && projects) rememberThemes(isLook(chosenLook) ? chosenLook : pageLook(), globalTheme, projects);
  }, [globalTheme, projects, chosenLook]);
  const setGlobalTheme = (next: string) => {
    if (isThemeName(next)) patchSettings.mutate({ theme: next });
  };
  const choseLook = useRef(false);
  const setLook = (next: string) => {
    if (!isLook(next)) return;
    choseLook.current = true;
    patchSettings.mutate({ look: next });
  };
  // The bar in which it was chosen is another one now, and the focus went with the old one.
  useEffect(() => {
    if (choseLook.current && document.activeElement === document.body) focusPage();
    choseLook.current = false;
  }, [look]);

  const questions = overview.data?.decisions.length ?? 0;
  const waiting = overview.data?.waiting ?? [];
  const answeredTodos = waiting.filter((w) => w.kind === "todo_answered").length;
  const waitingItems = waiting.length - answeredTodos;
  const needsYou = questions + waiting.length;
  // Who asks to be let in. A server in local mode lets nobody in and is not asked.
  const pairings = usePairings(remote && listRequests);
  const wantIn = pairings.data?.filter((p) => p.state === "waiting").length ?? 0;
  const calling = needsYou + wantIn;

  const sorted = useMemo(() => {
    const needs = needsOf(overview.data);
    return needsFirst(sortProjects(projects ?? []), needs).map((project) => ({ project, needs: needs.get(project.handle) ?? 0 }));
  }, [overview.data, projects]);

  useEffect(() => {
    document.title = calling > 0 ? `(${calling}) AIPM` : "AIPM";
  }, [calling]);

  useEffect(() => {
    const onNavigate = (e: Event) => {
      const url = (e as CustomEvent<string>).detail;
      if (typeof url === "string") navigate(url);
    };
    window.addEventListener(NAVIGATE_EVENT, onNavigate);
    return () => window.removeEventListener(NAVIGATE_EVENT, onNavigate);
  }, [navigate]);

  const frame: FrameProps = {
    children: <Outlet />,
    live,
    calling,
    needsYou: {
      count: needsYou,
      words:
        [
          questions > 0 && `${questions} open ${questions === 1 ? "decision" : "decisions"}`,
          waitingItems > 0 && `${waitingItems} ${waitingItems === 1 ? "module or phase" : "modules or phases"}`,
          answeredTodos > 0 && `${answeredTodos} answered ${answeredTodos === 1 ? "todo" : "todos"}`,
        ]
          .filter(Boolean)
          .join(" and ") + " waiting for you",
    },
    projects: sorted,
    notify,
    account: remote ? { signOut: () => signOut.mutate(), leaving: signOut.isPending } : undefined,
    pairings: pairings.data,
    theme,
    setTheme: (next) => setTheme(next as ThemeChoice),
    colour: globalTheme ?? "sunny",
    setColour: setGlobalTheme,
    look,
    setLook,
  };

  return (
    <Dialog
      open={paletteOpen}
      onOpenChange={(open) => {
        setPaletteOpen(open);
        if (open) setPaletteRun((n) => n + 1);
      }}
    >
      <Frame {...frame} />

      <Palette
        key={paletteRun}
        onDone={() => setPaletteOpen(false)}
        prefs={{
          theme,
          setTheme,
          alerts: notify.state,
          toggleAlerts: notify.toggle,
          palette: globalTheme ?? "sunny",
          setPalette: setGlobalTheme,
          look,
          setLook,
        }}
      />
      <UpdateNotice />
      <ConfirmHost />
      <Toasts />
    </Dialog>
  );
}
