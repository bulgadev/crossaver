-- Schema version 4: signing in with Google or GitHub.

-- An identity is an account at a sign-in provider, linked to a crossaver
-- account. The provider's own user id is the key, not the email address,
-- so changing the address at the provider doesn't lose the link.
CREATE TABLE identities (
    provider      TEXT    NOT NULL,            -- "google", "github"
    subject       TEXT    NOT NULL,            -- the provider's id for the user
    account_id    INTEGER NOT NULL REFERENCES accounts(id),
    email         TEXT    NOT NULL,            -- the verified address it came with, for the account page
    created_at    INTEGER NOT NULL,
    last_used_at  INTEGER,
    PRIMARY KEY (provider, subject)
) WITHOUT ROWID;
CREATE INDEX identities_account ON identities (account_id);
