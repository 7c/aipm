import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useUiBuild } from "../api/queries";
import { cx } from "../lib/cx";
import { focusBack, keepFocus, MOMENT, useAwake } from "../lib/onTop";
import { useKeyShield } from "../lib/pageKeys";
import { page, pageBuild } from "../lib/uiBuild";
import { AgentFace } from "./Bot";
import { Button } from "./ui";

/** How long Later lasts. */
const HOUR = 3_600_000;

/** In a corner, on a phone above the navigation. It lies over the page, so that nothing moves under a finger. */
const PLACE = "fixed z-20 max-sm:inset-x-3 max-sm:bottom-[calc(var(--bar-bottom)+0.75rem)] sm:bottom-5 sm:left-5 sm:w-96";

/**
 * Says that the server was updated while this tab stayed open, and offers to reload it. It never
 * reloads by itself: an answer may be half typed.
 */
export function UpdateNotice() {
  const [mine] = useState(pageBuild);
  const theirs = useUiBuild(mine !== null).data ?? null;
  // The build the human does not want to hear of now. Another one is news again.
  const [later, setLater] = useState<string | null>(null);
  useEffect(() => {
    if (later === null) return;
    const timer = window.setTimeout(() => setLater(null), HOUR);
    return () => window.clearTimeout(timer);
  }, [later]);
  // The room the notice took still catches clicks for a moment: the second one of a double click
  // on Later must not hit the page below.
  const [closed, setClosed] = useState<{ height: number } | null>(null);
  useEffect(() => {
    if (!closed) return;
    const timer = window.setTimeout(() => setClosed(null), MOMENT);
    return () => window.clearTimeout(timer);
  }, [closed]);
  const shieldKeys = useKeyShield(MOMENT);

  const news = mine !== null && theirs !== null && theirs !== mine && theirs !== later ? theirs : null;
  return (
    <>
      <p role="status" data-testid="update-status" className="sr-only">
        {news && "AIPM was updated. Reload this tab to get the new version."}
      </p>
      {news && (
        <Notice
          onLater={() => {
            setLater(news);
            shieldKeys();
          }}
          onGone={(height, cameFrom) => {
            setClosed({ height });
            if (cameFrom === undefined) return;
            shieldKeys();
            focusBack(cameFrom);
          }}
        />
      )}
      {!news && closed && (
        <div aria-hidden data-testid="update-shield" onMouseDown={keepFocus} className={PLACE} style={{ height: closed.height }} />
      )}
    </>
  );
}

interface NoticeProps {
  onLater: () => void;
  /** It went, by Later or because the update was taken back. With where the focus was before, if it is in here now. */
  onGone: (height: number, cameFrom?: HTMLElement | null) => void;
}

function Notice({ onLater, onGone }: NoticeProps) {
  const box = useRef<HTMLElement>(null);
  const cameFrom = useRef<HTMLElement | null>(null);
  const gone = useRef(onGone);
  useLayoutEffect(() => {
    gone.current = onGone;
  });
  useLayoutEffect(() => {
    const el = box.current!;
    const root = document.documentElement;
    // Room at the end of every page, so that its last lines can be scrolled clear of the notice. It
    // stays when the notice goes: taking it away would make the page jump.
    const measure = () => root.style.setProperty("--notice", `${el.offsetHeight}px`);
    measure();
    root.dataset.noticeRoom = "";
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => {
      observer.disconnect();
      gone.current(el.offsetHeight, el.contains(document.activeElement) ? cameFrom.current : undefined);
    };
  }, []);
  const { shown, awake } = useAwake();
  return (
    <section
      ref={box}
      onMouseDown={keepFocus}
      onFocus={(e) => {
        if (e.relatedTarget instanceof HTMLElement && !e.currentTarget.contains(e.relatedTarget)) cameFrom.current = e.relatedTarget;
      }}
      aria-label="AIPM was updated"
      data-testid="update-notice"
      className={cx(PLACE, "sticker pop-in space-y-2.5 rounded-2xl bg-info-soft p-3 text-fg")}
    >
      <div className="flex items-center gap-2.5">
        <AgentFace mood="happy" size={34} title="" />
        <div className="min-w-0 flex-1">
          <h2 className="text-base leading-snug font-semibold">AIPM was updated</h2>
          <p className="text-sm">Done typing? Then reload this tab.</p>
        </div>
      </div>
      <div className="grid grid-cols-2 gap-2.5">
        <Button data-testid="update-later" className="min-h-11" disabled={!shown} focusableWhenDisabled onClick={() => awake() && onLater()}>
          Later
        </Button>
        <Button
          kind="primary"
          data-testid="update-reload"
          className="min-h-11"
          disabled={!shown}
          focusableWhenDisabled
          onClick={() => awake() && page.reload()}
        >
          Reload
        </Button>
      </div>
    </section>
  );
}
