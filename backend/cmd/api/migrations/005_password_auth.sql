ALTER TABLE users ALTER COLUMN google_sub DROP NOT NULL;
ALTER TABLE users ADD COLUMN password_hash TEXT;
CREATE UNIQUE INDEX users_password_email_unique ON users (lower(email)) WHERE password_hash IS NOT NULL;
CREATE TABLE password_auth_limits (
 key_hash TEXT PRIMARY KEY,
 attempts INTEGER NOT NULL,
 resets_at TIMESTAMPTZ NOT NULL
);
