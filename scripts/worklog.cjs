// worklog.cjs DATABASE [OLDER BEFORE NEWEST]: gives each project of a demo server four weeks of
// invented agent work, for the picture of the heatmap, and with three versions also what the
// demo's machines ran on each of those days, for the picture of the version map. Only for demo
// data: it writes into the log of events, before the first one that is there.
const { DatabaseSync } = require("node:sqlite");

const db = new DatabaseSync(process.argv[2]);
const HOUR = 3600e3, DAY = 24 * HOUR;
/** A time as the server writes it: in UTC, with nine digits behind the second. */
const stored = (ms) => new Date(ms).toISOString().replace("Z", "000000Z");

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
  add.run(first - events.length + i, stored(e.at), e.p.id, e.p.handle, e.session, e.session, `Claude is ${e.state}`, JSON.stringify({ state: e.state })),
);
db.exec("COMMIT");
console.log(`${events.length / 2} stretches of work in ${projects.length} projects`);

// Which AIPM each machine of the demo ran, day by day, up to yesterday: what its hooks say today
// is written by the server itself. [host, user, agent, the days of the week it works, and since
// how many days it runs: the version before, the newest one, and the newest files].
const [older, before, newest] = process.argv.slice(3);
if (newest) {
  const MACHINES = [
    { host: "studio", user: "dev", agent: "claude", days: [1, 2, 3, 4, 5], before: 19, newest: 6, files: 6 },
    { host: "macmini", user: "mia", agent: "codex", days: [1, 2, 3, 4, 5, 6], before: -1, newest: -1, files: -1 },
    { host: "warehouse", user: "etl", agent: "claude", days: [0, 1, 2, 3, 4, 5, 6], before: 16, newest: 4, files: -1 },
  ];
  const ran = db.prepare(`INSERT OR IGNORE INTO version_days (host, user, agent, day, tools, plugin, first_at, last_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`);
  const version = (back, m, since) => (back <= m[since] ? newest : back <= m.before ? before : older);
  let rows = 0;
  db.exec("BEGIN");
  for (const m of MACHINES)
    for (let back = 27; back >= 1; back--) {
      const at = new Date(Date.now() - back * DAY).setUTCHours(9, 20, 0, 0);
      if (!m.days.includes(new Date(at).getUTCDay())) continue;
      const day = new Date(at).toISOString().slice(0, 10);
      rows += ran.run(m.host, m.user, m.agent, day, version(back, m, "newest"), version(back, m, "files"), stored(at), stored(at + 7 * HOUR)).changes;
    }
  db.exec("COMMIT");
  console.log(`${rows} days of ${MACHINES.length} machines`);
}
