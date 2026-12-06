-- Schema version 6: access tokens for the public API.

-- A token lets a program act for an account, limited to its scopes. Only
-- the hash of the token is kept; the token itself is shown once.
CREATE TABLE access_tokens (
    id            INTEGER PRIMARY KEY,
    account_id    INTEGER NOT NULL REFERENCES accounts(id),
    name          TEXT    NOT NULL,           -- what it's for, as its owner put it
    token_hash    TEXT    NOT NULL UNIQUE,
    scopes        TEXT    NOT NULL,           -- space-separated: saves:read saves:write devices:read
    created_at    INTEGER NOT NULL,
    expires_at    INTEGER,                    -- NULL: doesn't expire
    last_used_at  INTEGER
);
CREATE INDEX access_tokens_account ON access_tokens (account_id);
