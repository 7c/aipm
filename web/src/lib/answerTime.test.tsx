import { fireEvent, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it } from "vitest";
import { useHeatmap } from "../api/queries";
import { edgesBefore, RANGES } from "./heat";
import { useAnswerTime } from "./time";
import { mockApi, renderApp } from "../test/harness";

const day = RANGES[0]!;
const hour = 3_600_000;
const top = Math.floor(Date.now() / hour) * hour + hour;
const first = edgesBefore(day, new Date(top)).map((e) => e.toISOString());
const next = edgesBefore(day, new Date(top + hour)).map((e) => e.toISOString());

function Probe() {
  const [edges, setEdges] = useState(first);
  const map = useHeatmap(60, edges);
  const asOf = useAnswerTime(map);
  return (
    <button data-testid="probe" onClick={() => setEdges(next)}>
      {JSON.stringify({ placeholder: map.isPlaceholderData, answered: map.data !== undefined, library: map.dataUpdatedAt, asOf })}
    </button>
  );
}

const shown = () => JSON.parse(screen.getByTestId("probe").textContent!) as { placeholder: boolean; answered: boolean; library: number; asOf: number };

describe("the moment an answer on screen is of", () => {
  // While the answer to the question before is still shown, the library says 0 for the new one:
  // read as the year 1970, every step would be "so far" and no day "Today".
  it("stays the moment that answer came while the next one is on its way", async () => {
    let asked = 0;
    mockApi({
      "GET /api/v1/heatmap": (call) => {
        asked++;
        if (asked > 1) return new Promise(() => {}); // the second answer does not come yet
        const edges = call.search.get("edges")!.split(",");
        const zeros = Array.from({ length: edges.length - 1 }, () => 0);
        return { json: { from: edges[0], until: edges.at(-1), step_minutes: 60, edges, together: { minutes: zeros, most: zeros, total_minutes: 0 }, projects: [] } };
      },
    });
    const before = Date.now();
    renderApp(<Probe />);
    await waitFor(() => expect(shown().answered).toBe(true));
    const came = shown().asOf;
    expect(came).toBeGreaterThanOrEqual(before);
    expect(came).toBe(shown().library);

    fireEvent.click(screen.getByTestId("probe"));
    await waitFor(() => expect(shown().placeholder).toBe(true));
    expect(shown().library).toBe(0);
    expect(shown().asOf).toBe(came);
  });
});
