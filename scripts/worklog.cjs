// worklog.cjs DATABASE: gives each project of a demo server four weeks of invented agent work, for
// the picture of the heatmap. Only for demo data: it writes into the log of events, before the
// first one that is there.
const { DatabaseSync } = require("node:sqlite");

const db = new DatabaseSync(process.argv[2]);
const HOUR = 3600e3, DAY = 24 * HOUR;

// The same numbers every time, so that the picture only changes when the page does.
let seed = 7;
const random = () => (seed = (seed * 48271) % 2147483647) / 2147483647;

/** Each project has hours of its own: [from, to, chance that an hour has work, minutes at most, agents at once]. */
const HABITS = [
  { days: [1, 2, 3, 4, 5], shifts: [[9, 19, 0.85, 55, 3], [22, 30, 0.35, 60, 1]] },
  { days: [1, 2, 3, 4, 5, 6], shifts: [[8, 12, 0.6, 40, 2], [14, 18, 0.7, 50, 1]] },
  { days: [0, 6], shifts: [[10, 23, 0.7, 45, 1]] },
  { days: [2, 4], shifts: [[13, 17, 0.5, 25, 1]] },
  { days: [0, 1, 2, 3, 4, 5, 6], shifts: [[1, 5, 0.75, 58, 2]] },
  { days: [3], shifts: [[15, 16, 0.6, 12, 1]] },
];

const projects = db.prepare("SELECT id, handle FROM projects WHERE archived = 0 ORDER BY created_at").all();
const end = Date.now() - 40 * 60e3; // what the demo's own agents did comes after it
const midnight = new Date().setHours(0, 0, 0, 0);
const events = [];
projects.forEach((p, i) => {
  const habit = HABITS[i];
  if (!habit) return;
  for (let back = 28; back >= 0; back--) {
    const day = new Date(midnight - back * DAY + HOUR * 2);
    if (!habit.days.includes(day.getDay()) && random() > 0.12) continue;
    for (const [from, to, chance, most, agents] of habit.shifts)
      for (let agent = 0; agent < agents; agent++)
        for (let hour = from; hour < to; hour++) {
          if (random() > chance / (agent + 1)) continue;
          const start = day.setHours(0, 0, 0, 0) + hour * HOUR + random() * 10 * 60e3;
          const stop = start + (0.25 + 0.75 * random()) * most * 60e3;
          if (stop > end) continue;
          const session = `claude:demo-${i}-${agent}`;
          events.push({ at: start, state: "working", p, session }, { at: stop, state: "idle", p, session });
        }
  }
});
events.sort((a, b) => a.at - b.at);

const first = db.prepare("SELECT COALESCE(min(seq), 1) AS seq FROM events").get().seq;
const add = db.prepare(`INSERT INTO events (seq, ts, type, project_id, project_handle, session_id, actor, summary, data)
  VALUES (?, ?, 'session.state', ?, ?, ?, ?, ?, ?)`);
db.exec("BEGIN");
events.forEach((e, i) =>
  add.run(first - events.length + i, new Date(e.at).toISOString(), e.p.id, e.p.handle, e.session, e.session, `Claude is ${e.state}`, JSON.stringify({ state: e.state })),
);
db.exec("COMMIT");
console.log(`${events.length / 2} stretches of work in ${projects.length} projects`);
