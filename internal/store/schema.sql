-- Schema version 1, as first released. Later versions are migrate_vN.sql,
-- applied in order on top of this one. Times are Unix seconds.

CREATE TABLE players (
    id          INTEGER PRIMARY KEY,
    name        TEXT    NOT NULL UNIQUE,
    created_at  INTEGER NOT NULL
);

CREATE TABLE devices (
    id            INTEGER PRIMARY KEY,
    name          TEXT    NOT NULL,
    kind          TEXT    NOT NULL,          -- switch, wiiu, agent, ...
    token_hash    TEXT    NOT NULL UNIQUE,   -- sha256 of the bearer token
    created_at    INTEGER NOT NULL,
    last_seen_at  INTEGER,
    revoked_at    INTEGER
);

-- A device asking to be paired. The device holds poll_secret; the user
-- types code into the web panel. The token is minted when the device polls
-- after approval, so it is never stored in clear.
CREATE TABLE pairings (
    id           INTEGER PRIMARY KEY,
    code         TEXT    NOT NULL UNIQUE,
    poll_hash    TEXT    NOT NULL UNIQUE,
    name         TEXT    NOT NULL,
    kind         TEXT    NOT NULL,
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    approved_at  INTEGER,
    device_id    INTEGER REFERENCES devices(id)
);

-- A user profile on one device: a Switch account, an Eden user, a Wii U
-- persistent ID. Bound to a player in the panel. Also the unit that holds a
-- sync position, since two profiles on one device hold different saves.
CREATE TABLE profiles (
    id             INTEGER PRIMARY KEY,
    device_id      INTEGER NOT NULL REFERENCES devices(id),
    local_id       TEXT    NOT NULL,
    label          TEXT    NOT NULL DEFAULT '',
    player_id      INTEGER REFERENCES players(id),
    first_seen_at  INTEGER NOT NULL,
    UNIQUE (device_id, local_id)
);

CREATE TABLE games (
    id     TEXT PRIMARY KEY,                 -- "switch:0100F2C0115B6000"
    title  TEXT NOT NULL DEFAULT ''
);

CREATE TABLE lines (
    id         INTEGER PRIMARY KEY,
    player_id  INTEGER NOT NULL REFERENCES players(id),
    game_id    TEXT    NOT NULL REFERENCES games(id),
    head_id    INTEGER REFERENCES snapshots(id),
    UNIQUE (player_id, game_id)
);

CREATE TABLE snapshots (
    id               INTEGER PRIMARY KEY,
    line_id          INTEGER NOT NULL REFERENCES lines(id),
    content_hash     TEXT    NOT NULL,
    manifest         BLOB    NOT NULL,       -- canonical form, see internal/manifest
    total_size       INTEGER NOT NULL,
    file_count       INTEGER NOT NULL,
    parent_id        INTEGER REFERENCES snapshots(id),
    merge_parent_id  INTEGER REFERENCES snapshots(id),
    profile_id       INTEGER REFERENCES profiles(id),  -- NULL for snapshots made in the panel
    game_version     TEXT    NOT NULL DEFAULT '',
    pinned           INTEGER NOT NULL DEFAULT 0,
    note             TEXT    NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL
);
CREATE INDEX snapshots_line ON snapshots (line_id, id);

-- The snapshot each profile last synced on each line.
CREATE TABLE bases (
    profile_id   INTEGER NOT NULL REFERENCES profiles(id),
    line_id      INTEGER NOT NULL REFERENCES lines(id),
    snapshot_id  INTEGER NOT NULL REFERENCES snapshots(id),
    updated_at   INTEGER NOT NULL,
    PRIMARY KEY (profile_id, line_id)
);

-- One open conflict per profile per line. branch_id is the tip of the
-- profile's branch and moves if the user keeps playing before resolving.
CREATE TABLE conflicts (
    id             INTEGER PRIMARY KEY,
    line_id        INTEGER NOT NULL REFERENCES lines(id),
    profile_id     INTEGER NOT NULL REFERENCES profiles(id),
    branch_id      INTEGER NOT NULL REFERENCES snapshots(id),
    opened_at      INTEGER NOT NULL,
    resolved_at    INTEGER,
    resolution     TEXT,                     -- kept_head, kept_branch, converged
    result_id      INTEGER REFERENCES snapshots(id)
);
CREATE UNIQUE INDEX conflicts_open ON conflicts (line_id, profile_id) WHERE resolved_at IS NULL;

CREATE TABLE settings (
    key    TEXT PRIMARY KEY,
    value  TEXT NOT NULL
);
