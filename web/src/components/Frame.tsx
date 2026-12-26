import { useWide } from "../lib/viewport";
import { Bar, Rail } from "./FrameBars";
import type { FrameProps } from "./frameParts";
import { PairingCard } from "./PairingCard";

/**
 * What stands around the page: the projects at the side, or a bar at the top where there is no
 * room for that. The page itself stays the same element in both, so that what is being written
 * here stays when the window gets wider or narrower.
 */
export function Frame(props: FrameProps) {
  const wide = useWide();
  return (
    <div className={wide ? "grid min-h-dvh grid-cols-[15.5rem_minmax(0,1fr)]" : "flex min-h-dvh flex-col"}>
      {wide ? <Rail key="rail" {...props} /> : <Bar key="bar" {...props} />}
      <div key="page" className="flex min-w-0 flex-1 flex-col">
        {wide && props.account && (
          <header className="sticky top-0 z-30">
            <PairingCard pairings={props.pairings} />
          </header>
        )}
        <main className="mx-auto w-full max-w-[1240px] flex-1 px-3 pt-4 pb-24 sm:px-5 sm:pt-5 sm:pb-8 lg:px-8 lg:pt-6">{props.children}</main>
      </div>
    </div>
  );
}
