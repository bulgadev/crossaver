-- Schema version 8: passwords and email token purposes.
--
-- Accounts may hold an Argon2id password hash. NULL means the account
-- signs in with email, a passkey, or a linked provider, and can add a
-- password later in Settings.
ALTER TABLE accounts ADD COLUMN password_hash TEXT;

-- Login tokens now cover three separate flows: signing in ("login"),
-- confirming a new password account ("signup", holding the hashed
-- password until the address is confirmed), and resetting a password
-- ("reset"). Each flow accepts only its own purpose.
ALTER TABLE login_tokens ADD COLUMN purpose TEXT NOT NULL DEFAULT 'login';
ALTER TABLE login_tokens ADD COLUMN password_hash TEXT;
