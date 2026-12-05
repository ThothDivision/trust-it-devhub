CREATE TABLE users (
 user_id UUID PRIMARY KEY,
 google_sub TEXT UNIQUE NOT NULL,
 email TEXT NOT NULL,
 name TEXT NOT NULL,
 role TEXT NOT NULL CHECK (role IN ('admin','producer','merchant')),
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE user_sessions (
 token_hash TEXT PRIMARY KEY,
 user_id UUID NOT NULL REFERENCES users(user_id),
 expires_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE oauth_flows (
 token_hash TEXT PRIMARY KEY,
 role TEXT NOT NULL CHECK (role IN ('producer','merchant')),
 expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX user_sessions_expiry ON user_sessions(expires_at);
