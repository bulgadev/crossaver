-- Schema version 3: passkeys.

-- The WebAuthn user handle: 32 random bytes that a passkey stores and
-- hands back at sign-in, which says which account it belongs to. Random
-- rather than the account id, so a passkey doesn't reveal how many
-- accounts the server has. Set when the account adds its first passkey.
ALTER TABLE accounts ADD COLUMN user_handle BLOB;
CREATE UNIQUE INDEX accounts_user_handle ON accounts (user_handle);

CREATE TABLE passkeys (
    id            BLOB    PRIMARY KEY,         -- the credential id the authenticator chose
    account_id    INTEGER NOT NULL REFERENCES accounts(id),
    name          TEXT    NOT NULL,            -- "Mac", "Security key": for the account page
    credential    BLOB    NOT NULL,            -- public key, flags and counter, as JSON
    created_at    INTEGER NOT NULL,
    last_used_at  INTEGER
);
CREATE INDEX passkeys_account ON passkeys (account_id);
