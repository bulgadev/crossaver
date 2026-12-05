# Server

`transaver-server` is one binary: the device API, the web panel, the
database and the blob store. It's pure Go (the SQLite driver is
`modernc.org/sqlite`), so it cross-compiles with no C toolchain.

## Running it

```sh
go build -o transaver-server ./cmd/transaver-server
./transaver-server -addr :8420 -data /var/lib/transaver
```

| Flag | Environment | Default |
|---|---|---|
| `-addr` | `TRANSAVER_ADDR` | `:8420` |
| `-data` | `TRANSAVER_DATA` | `data` |
| `-debug` | `TRANSAVER_DEBUG` | off (logs every request when on) |

Or with Docker, using the `Dockerfile` at the root of the repository:

```sh
docker build -t transaver-server .
docker run -d --name transaver -p 8420:8420 -v transaver-data:/data transaver-server
docker logs transaver
```

The image runs as the distroless `nonroot` user (uid 65532). A named
volume gets the right ownership automatically. If you bind-mount a host
folder instead, make it writable by uid 65532.

On first start it prints the admin token once. That token logs you into
the panel. If you lose it, stop the server and run
`transaver-server reset-admin-token -data ...`.

See [security.md](security.md) before exposing it beyond your home
network: the server itself doesn't do TLS.

## Data folder

```
data/
  transaver.db          SQLite, WAL mode (plus -wal and -shm files)
  blobs/ab/cd/<sha256>  file contents, stored once each
```

To back up, stop the server and copy the folder. Or, while it runs, use
`sqlite3 transaver.db ".backup out.db"` and copy `blobs/`. Blobs are
never modified after they're written, so copying them while the server
runs is safe.

## Database

The schema is `internal/store/schema.sql`. Its version is in
`PRAGMA user_version`, and the server migrates it on start.

| Table | Holds |
|---|---|
| `players` | people |
| `devices` | paired devices: name, kind, token hash, last seen, revoked |
| `pairings` | pairing requests in flight |
| `profiles` | a device's local profiles, and the player each is bound to |
| `games` | game ids and titles |
| `lines` | one per (player, game), with its head |
| `snapshots` | manifest (canonical text), content hash, size, parent, merge parent, the profile that made it, pinned, note |
| `bases` | per (profile, line): the snapshot that profile last synced |
| `conflicts` | open and resolved conflicts. At most one open per (line, profile). |
| `settings` | the admin token hash |

The database runs with a single connection. Every write is a short
`BEGIN IMMEDIATE` transaction, so the sync rule always sees a consistent
state, and two devices committing at once are serialised, not raced.

## Panel

templ components rendered on the server, with htmx for the parts that
update in place. There's no build step for the browser: htmx is vendored
in `internal/server/static`.

- **Dashboard**: open conflicts first, then every line with its player,
  latest snapshot and the device it came from. A pairing box at the top
  refreshes every 3 seconds, so a code shows up while you're looking at
  the console. You can also type the code in by hand.
- **Line**: the history as a graph. Lane 0 is the head's ancestry, and
  branches from conflicts get their own lanes. Snapshots can be
  downloaded as a zip, pinned or restored. Open conflicts show both sides
  with a button to keep each.
- **Devices**: paired devices, each with its profiles and a player picker
  per profile, plus a revoke button.

The templates are in `internal/server/panel.templ`. After editing it, run
`templ generate`; the generated `panel_templ.go` is committed, so a plain
`go build` works without templ installed.
