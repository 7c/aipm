import { cx } from "../lib/cx";
import { useWide } from "../lib/look";
import { ClassicBar } from "./FrameClassic";
import { Bar, Rail } from "./FrameClear";
import type { FrameProps } from "./frameParts";
import { PairingCard } from "./PairingCard";

/**
 * What stands around the page: the projects at the side, or a bar at the top where there is no
 * room for that, and the bar of the classic look. The page itself stays the same element in all
 * of them. The look can change from another browser while something is being written here.
 */
export function Frame(props: FrameProps) {
  const wide = useWide();
  const classic = props.look === "classic";
  const atTheSide = wide && !classic;
  return (
    <div className={atTheSide ? "grid min-h-dvh grid-cols-[15.5rem_minmax(0,1fr)]" : classic ? "flex min-h-screen flex-col" : "flex min-h-dvh flex-col"}>
      {classic ? <ClassicBar key="classic" {...props} /> : atTheSide ? <Rail key="rail" {...props} /> : <Bar key="bar" {...props} />}
      <div key="page" className="flex min-w-0 flex-1 flex-col">
        {atTheSide && props.account && (
          <header className="sticky top-0 z-30">
            <PairingCard pairings={props.pairings} />
          </header>
        )}
        <main
          className={cx("mx-auto w-full flex-1 px-3 pt-4 pb-24 sm:px-5 sm:pt-5 sm:pb-8", classic ? "max-w-[1320px]" : "max-w-[1240px] lg:px-8 lg:pt-6")}
        >
          {props.children}
        </main>
      </div>
    </div>
  );
}
