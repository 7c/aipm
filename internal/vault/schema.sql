-- A stamp says that the vault itself wrote what an entry says, see stamp.go.
CREATE TABLE IF NOT EXISTS vault (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  kdf TEXT NOT NULL, salt BLOB NOT NULL, sealed_key BLOB NOT NULL, epoch BLOB NOT NULL, created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS passkeys (
  id TEXT PRIMARY KEY, credential TEXT NOT NULL UNIQUE, public_key BLOB NOT NULL, name TEXT NOT NULL,
  count INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, used_at TEXT, stamp BLOB NOT NULL
);
-- The keys of co-admins and of AIPM servers. Only a hash is kept; removed ones stay for the log.
CREATE TABLE IF NOT EXISTS keys (
  id TEXT PRIMARY KEY, kind TEXT NOT NULL, name TEXT NOT NULL, hash BLOB NOT NULL UNIQUE, rights TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL, used_at TEXT, removed_at TEXT, stamp BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS services (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, driver TEXT NOT NULL, address TEXT NOT NULL, login BLOB NOT NULL,
  ceiling TEXT, created_at TEXT NOT NULL, created_by TEXT NOT NULL, removed_at TEXT, stamp BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS packages (
  id TEXT PRIMARY KEY, service_id TEXT NOT NULL REFERENCES services(id), title TEXT NOT NULL, rights TEXT NOT NULL,
  max_hours INTEGER NOT NULL, created_by TEXT NOT NULL, changed_at TEXT NOT NULL, removed_at TEXT
);
-- A request keeps what was asked for as it was then: that is what is approved.
CREATE TABLE IF NOT EXISTS requests (
  id TEXT PRIMARY KEY, client_id TEXT NOT NULL REFERENCES keys(id), project TEXT NOT NULL, project_name TEXT NOT NULL,
  package_id TEXT NOT NULL REFERENCES packages(id), package_title TEXT NOT NULL, service_id TEXT NOT NULL REFERENCES services(id),
  rights TEXT NOT NULL, hours INTEGER NOT NULL, reason TEXT NOT NULL, recipient TEXT NOT NULL, asked_from TEXT,
  offered_by TEXT NOT NULL, status TEXT NOT NULL, asked_at TEXT NOT NULL, answered_at TEXT, answered_by TEXT, note TEXT, stamp BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS requests_by_status ON requests(status, asked_at);
CREATE TABLE IF NOT EXISTS accesses (
  id TEXT PRIMARY KEY, request_id TEXT NOT NULL UNIQUE REFERENCES requests(id), service_id TEXT NOT NULL REFERENCES services(id),
  account TEXT NOT NULL, state TEXT NOT NULL, granted_by TEXT NOT NULL, granted_by_key TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL, ends_at TEXT NOT NULL, ended_at TEXT, ended_by TEXT, problem TEXT, sealed TEXT, made INTEGER NOT NULL DEFAULT 0,
  tries INTEGER NOT NULL DEFAULT 0, next_try TEXT NOT NULL DEFAULT '', stamp BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS accesses_by_state ON accesses(state, ends_at);
CREATE TABLE IF NOT EXISTS log (
  seq INTEGER PRIMARY KEY AUTOINCREMENT, at TEXT NOT NULL, by TEXT NOT NULL, action TEXT NOT NULL, summary TEXT NOT NULL,
  project TEXT NOT NULL DEFAULT ''
);
