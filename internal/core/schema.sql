CREATE TABLE IF NOT EXISTS projects (
  id          TEXT PRIMARY KEY,
  handle      TEXT NOT NULL UNIQUE,
  name        TEXT NOT NULL,
  loc_user    TEXT NOT NULL,
  loc_host    TEXT NOT NULL,
  loc_path    TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  archived    INTEGER NOT NULL DEFAULT 0,
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL,
  UNIQUE (loc_host, loc_path)
);

CREATE TABLE IF NOT EXISTS plans (
  id          TEXT PRIMARY KEY,
  project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  code        TEXT NOT NULL,
  title       TEXT NOT NULL,
  goal        TEXT NOT NULL DEFAULT '',
  status      TEXT NOT NULL,
  doc_version INTEGER NOT NULL DEFAULT 0,
  created_by  TEXT,
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL,
  UNIQUE (project_id, code)
);

CREATE TABLE IF NOT EXISTS plan_documents (
  plan_id    TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
  version    INTEGER NOT NULL,
  body       TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (plan_id, version)
);

CREATE TABLE IF NOT EXISTS items (
  id              TEXT PRIMARY KEY,
  plan_id         TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
  parent_id       TEXT REFERENCES items(id) ON DELETE CASCADE,
  ref             TEXT NOT NULL,
  path            TEXT NOT NULL,
  title           TEXT NOT NULL,
  summary         TEXT NOT NULL DEFAULT '',
  status          TEXT NOT NULL DEFAULT 'todo',
  prev_status     TEXT,
  note            TEXT,
  depth           INTEGER NOT NULL,
  position        INTEGER NOT NULL,
  started_at      TEXT,
  finished_at     TEXT,
  status_since    TEXT NOT NULL,
  active_seconds  INTEGER NOT NULL DEFAULT 0,
  waiting_seconds INTEGER NOT NULL DEFAULT 0,
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL,
  UNIQUE (plan_id, path)
);

CREATE TABLE IF NOT EXISTS decisions (
  id            TEXT PRIMARY KEY,
  project_id    TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  plan_id       TEXT REFERENCES plans(id) ON DELETE SET NULL,
  item_id       TEXT REFERENCES items(id) ON DELETE SET NULL,
  code          TEXT NOT NULL,
  question      TEXT NOT NULL,
  context       TEXT NOT NULL DEFAULT '',
  options       TEXT NOT NULL DEFAULT '[]',
  allow_text    INTEGER NOT NULL DEFAULT 1,
  blocking      INTEGER NOT NULL DEFAULT 1,
  status        TEXT NOT NULL DEFAULT 'open',
  asked_by      TEXT,
  answer_option TEXT,
  answer_text   TEXT,
  answered_at   TEXT,
  created_at    TEXT NOT NULL,
  UNIQUE (project_id, code)
);

CREATE TABLE IF NOT EXISTS messages (
  id             TEXT PRIMARY KEY,
  project_id     TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  kind           TEXT NOT NULL,
  decision_id    TEXT REFERENCES decisions(id) ON DELETE SET NULL,
  item_id        TEXT REFERENCES items(id) ON DELETE SET NULL,
  body           TEXT NOT NULL,
  text           TEXT NOT NULL,
  target_session TEXT,
  status         TEXT NOT NULL DEFAULT 'queued',
  delivered_at   TEXT,
  delivered_via  TEXT,
  delivered_to   TEXT,
  acked_at       TEXT,
  created_at     TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS delivery_attempts (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
  at         TEXT NOT NULL,
  mechanism  TEXT NOT NULL,
  session    TEXT,
  ok         INTEGER NOT NULL,
  detail     TEXT
);

CREATE TABLE IF NOT EXISTS sessions (
  id               TEXT PRIMARY KEY,
  agent            TEXT NOT NULL,
  native_id        TEXT NOT NULL,
  project_id       TEXT REFERENCES projects(id) ON DELETE SET NULL,
  cwd              TEXT NOT NULL DEFAULT '',
  root             TEXT NOT NULL DEFAULT '',
  host             TEXT NOT NULL DEFAULT '',
  user             TEXT NOT NULL DEFAULT '',
  state            TEXT NOT NULL,
  state_since      TEXT NOT NULL,
  last_seen        TEXT NOT NULL,
  started_at       TEXT NOT NULL,
  ended_at         TEXT,
  activity         TEXT,
  attention_reason TEXT,
  model            TEXT,
  transcript       TEXT
);

CREATE TABLE IF NOT EXISTS events (
  seq            INTEGER PRIMARY KEY AUTOINCREMENT,
  ts             TEXT NOT NULL,
  type           TEXT NOT NULL,
  project_id     TEXT,
  project_handle TEXT,
  plan_id        TEXT,
  item_id        TEXT,
  decision_id    TEXT,
  session_id     TEXT,
  actor          TEXT NOT NULL,
  summary        TEXT NOT NULL,
  data           TEXT NOT NULL DEFAULT '{}'
);

CREATE INDEX IF NOT EXISTS idx_plans_project     ON plans (project_id);
CREATE INDEX IF NOT EXISTS idx_items_plan        ON items (plan_id, position);
CREATE INDEX IF NOT EXISTS idx_decisions_project ON decisions (project_id, status);
CREATE INDEX IF NOT EXISTS idx_messages_project  ON messages (project_id, status);
CREATE INDEX IF NOT EXISTS idx_attempts_message  ON delivery_attempts (message_id);
CREATE INDEX IF NOT EXISTS idx_sessions_project  ON sessions (project_id, state);
CREATE INDEX IF NOT EXISTS idx_events_project    ON events (project_id, seq);
