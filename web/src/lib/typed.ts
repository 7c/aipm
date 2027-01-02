import { useEffect, useRef, useState } from "react";

/**
 * A field whose text is kept elsewhere, in the address of the page, which follows a moment
 * later. Shown from there alone, the field is put back to what the address still says between
 * two keys, and letters typed fast are lost. So what is typed shows at once; what comes back of
 * it later is not written over what was typed since; and what was changed elsewhere (Clear, back
 * and forward) is taken.
 */
export function useTyped(kept: string, keep: (next: string) => void): [string, (next: string) => void] {
  const [typed, setTyped] = useState(kept);
  // What was sent and has not come back yet, oldest first, with when it was sent.
  const sent = useRef<{ text: string; at: number }[]>([]);
  useEffect(() => {
    // What comes back does so within a moment. What did not was left out on the way, as a row of
    // changes may be taken for its last, and is not waited for any longer.
    const waiting = sent.current.filter((s) => Date.now() - s.at < STILL_ON_ITS_WAY);
    // The oldest that reads so: a letter typed, taken back and typed again is sent twice, and
    // the first comes back first. What was sent before it will not come any more.
    const at = waiting.findIndex((s) => s.text === kept);
    if (at >= 0) {
      sent.current = waiting.slice(at + 1);
      return;
    }
    sent.current = [];
    setTyped(kept);
  }, [kept]);
  return [
    typed,
    (next) => {
      sent.current = [...sent.current.slice(-200), { text: next, at: Date.now() }];
      setTyped(next);
      keep(next);
    },
  ];
}

/** How long what was sent may take to come back, in milliseconds: the address follows within one turn of the page. */
const STILL_ON_ITS_WAY = 2000;
