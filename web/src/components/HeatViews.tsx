import { NavLink } from "react-router-dom";
import { TAB_LINK } from "./ui";

/** The two views of the Heatmap page: when agents were at work, and which AIPM they ran. */
export function HeatViews() {
  return (
    <nav aria-label="Views of the heatmap" className="-mx-3 mb-4 flex gap-5 overflow-x-auto border-b border-line px-3 sm:mx-0 sm:px-0">
      <NavLink to="/heatmap" end className={TAB_LINK} data-testid="heat-view-work">
        At work
      </NavLink>
      <NavLink to="/heatmap/versions" className={TAB_LINK} data-testid="heat-view-versions">
        Versions
      </NavLink>
    </nav>
  );
}
