-- Schema version 2: accounts.
--
-- Everything a person owns hangs off an account: players, devices, and
-- through them lines, snapshots and the blobs those snapshots use. A server
-- upgraded from version 1 has one household's data and no accounts, so it
-- all goes to account 1, the owner, whose email is set at first-run setup.
--
-- Runs with foreign keys off (see Store.migrate), as SQLite's table rebuild
-- procedure requires.

CREATE TABLE accounts (
    id          INTEGER PRIMARY KEY,
    email       TEXT    UNIQUE,              -- lowercase; NULL until the owner claims an upgraded server
    is_owner    INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL
);

INSERT INTO accounts (id, email, is_owner, created_at)
SELECT 1, NULL, 1, CAST(strftime('%s', 'now') AS INTEGER)
WHERE EXISTS (SELECT 1 FROM players) OR EXISTS (SELECT 1 FROM devices);

CREATE TABLE players_v2 (
    id          INTEGER PRIMARY KEY,
    account_id  INTEGER NOT NULL REFERENCES accounts(id),
    name        TEXT    NOT NULL,
    created_at  INTEGER NOT NULL,
    UNIQUE (account_id, name)
);
INSERT INTO players_v2 (id, account_id, name, created_at)
SELECT id, 1, name, created_at FROM players;
DROP TABLE players;
ALTER TABLE players_v2 RENAME TO players;

CREATE TABLE devices_v2 (
    id            INTEGER PRIMARY KEY,
    account_id    INTEGER NOT NULL REFERENCES accounts(id),
    name          TEXT    NOT NULL,
    kind          TEXT    NOT NULL,
    token_hash    TEXT    NOT NULL UNIQUE,
    created_at    INTEGER NOT NULL,
    last_seen_at  INTEGER,
    revoked_at    INTEGER
);
INSERT INTO devices_v2 (id, account_id, name, kind, token_hash, created_at, last_seen_at, revoked_at)
SELECT id, 1, name, kind, token_hash, created_at, last_seen_at, revoked_at FROM devices;
DROP TABLE devices;
ALTER TABLE devices_v2 RENAME TO devices;

-- A pairing has no account until someone logged in approves its code.
ALTER TABLE pairings ADD COLUMN account_id INTEGER REFERENCES accounts(id);
UPDATE pairings SET account_id = 1 WHERE approved_at IS NOT NULL;

-- Game titles move onto lines. A global games table let one account name
-- a game for every other account.
CREATE TABLE lines_v2 (
    id         INTEGER PRIMARY KEY,
    player_id  INTEGER NOT NULL REFERENCES players(id),
    game_id    TEXT    NOT NULL,             -- "switch:0100F2C0115B6000"
    title      TEXT    NOT NULL DEFAULT '',
    head_id    INTEGER REFERENCES snapshots(id),
    UNIQUE (player_id, game_id)
);
INSERT INTO lines_v2 (id, player_id, game_id, title, head_id)
SELECT l.id, l.player_id, l.game_id, COALESCE(g.title, ''), l.head_id
FROM lines l LEFT JOIN games g ON g.id = l.game_id;
DROP TABLE lines;
ALTER TABLE lines_v2 RENAME TO lines;
DROP TABLE games;

-- Which blobs an account may read. A blob is stored once on disk however
-- many accounts upload it, but an account gets it on this list only by
-- uploading its bytes, so knowing a hash proves nothing.
CREATE TABLE account_blobs (
    account_id  INTEGER NOT NULL REFERENCES accounts(id),
    hash        TEXT    NOT NULL,
    PRIMARY KEY (account_id, hash)
) WITHOUT ROWID;

CREATE TABLE sessions (
    id            INTEGER PRIMARY KEY,
    account_id    INTEGER NOT NULL REFERENCES accounts(id),
    token_hash    TEXT    NOT NULL UNIQUE,
    created_at    INTEGER NOT NULL,
    expires_at    INTEGER NOT NULL,
    last_seen_at  INTEGER NOT NULL
);
CREATE INDEX sessions_account ON sessions (account_id);

-- A sign-in in progress. The email carries a link (link secret) and a
-- six-digit code; the code only works in the browser that asked for it
-- (browser secret, held in a cookie), so it can't be guessed from
-- anywhere else.
CREATE TABLE login_tokens (
    id            INTEGER PRIMARY KEY,
    email         TEXT    NOT NULL,
    link_hash     TEXT    NOT NULL UNIQUE,
    code_hash     TEXT    NOT NULL,
    browser_hash  TEXT    NOT NULL UNIQUE,
    created_at    INTEGER NOT NULL,
    expires_at    INTEGER NOT NULL,
    used_at       INTEGER,
    attempts      INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX login_tokens_email ON login_tokens (email, created_at);

DELETE FROM settings WHERE key = 'admin_token_hash';
