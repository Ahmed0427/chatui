-- Every username and group name, so the two can never collide.
CREATE TABLE IF NOT EXISTS names (
  name TEXT PRIMARY KEY
);

CREATE TABLE IF NOT EXISTS users (
  id        INTEGER PRIMARY KEY,
  username  TEXT NOT NULL UNIQUE REFERENCES names(name),
  pass_hash TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS conversations (
  id   INTEGER PRIMARY KEY,
  name TEXT UNIQUE REFERENCES names(name)  -- NULL = DM, set = group
);

CREATE TABLE IF NOT EXISTS members (
  conv_id INTEGER NOT NULL REFERENCES conversations(id),
  user_id INTEGER NOT NULL REFERENCES users(id),
  PRIMARY KEY (conv_id, user_id)
);

-- AUTOINCREMENT keeps ids strictly increasing, which sync relies on.
CREATE TABLE IF NOT EXISTS messages (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  conv_id    INTEGER NOT NULL REFERENCES conversations(id),
  sender_id  INTEGER NOT NULL REFERENCES users(id),
  text       TEXT NOT NULL,
  created_at INTEGER NOT NULL  -- unix ms
);
CREATE INDEX IF NOT EXISTS idx_msg_conv ON messages(conv_id, id);
