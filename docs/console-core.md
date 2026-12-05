# Console core

`console/core` is the sync engine the console apps share: the Switch
homebrew app and the Wii U plugin both compile it. It is C++17 with no
dependencies beyond the standard library and POSIX sockets and files,
which newlib provides on both consoles.

It does the same job as the Go engine in `internal/syncer`: scan a save,
ask the server for a plan, then push, pull or do nothing. The two are kept
in step by tests, not by convention (see [Testing](#testing)).

## Layout

| File | What it does |
| --- | --- |
| `result.hpp` | `Result<T>` and `Status`. Console builds have exceptions off, so every call that can fail returns one. `TSV_TRY` propagates an error. |
| `sha256.*` | Portable SHA-256. Loads words big-endian byte by byte, so it is the same code on the Wii U's PowerPC and on x86 or ARM. |
| `json.*` | A small JSON reader and writer. Integers only: the protocol has no fractions, and a fraction is rejected, not rounded. Input size and nesting depth are capped. |
| `manifest.*` | The canonical manifest and its hash, byte for byte like `internal/manifest`. Path validation is the same rule set, including UTF-8 well-formedness. |
| `http.*` | HTTP/1.1 over BSD sockets: one request per connection, streamed request bodies, Content-Length or chunked responses. Timeouts use `select()`, because the Wii U's sockets have no `SO_RCVTIMEO`. Response parsing is separate from the socket so tests feed it canned bytes. Plain HTTP only (see [Limits](#limits)). |
| `client.*` | One method per endpoint in the protocol. |
| `engine.*` | `Engine::sync(Target)`: the plan, push and pull steps. |
| `platform.hpp` | What a platform supplies: a `SaveStore` per save and a `Log`. |
| `folder_store.*` | A `SaveStore` over ordinary folders, used by the Wii U plugin and the native tools. Platforms can hook the moment before the swap and after it. |
| `file_log.*` | A `Log` that appends to a file on the SD card. |

## The save store

The engine never opens a file itself. A platform hands it a `SaveStore`:

```cpp
class SaveStore {
    Result<std::vector<Entry>> scan();               // hashed files, "account/..." and "device/..."
    Result<std::unique_ptr<Reader>> open(path);
    Status begin_replace();
    Result<std::unique_ptr<Writer>> create(path, size);
    Status commit_replace();
    void abort_replace();
};
```

Replacing is a transaction. Until `commit_replace`, the game must still
see the old save, and `abort_replace` must leave it untouched. How a
platform gets there differs:

- On the Switch, a mounted save filesystem is journaled. Writes are
  invisible until `fsFsCommit`, so the store deletes and writes inside
  the mount and commits once at the end. An abort unmounts without
  committing. The journal has a fixed size per save, so a restore larger
  than it can't be done in one commit; [switch-app.md](switch-app.md)
  covers what happens then.
- `FolderStore` writes every area in full to `<folder>.transaver-new`.
  Once all of them are complete, it swaps each one in through
  `<folder>.transaver-old`. If a crash interrupts the swap, the next
  `scan()` puts the old folder back. This is the same scheme as
  `internal/savefs` in Go.

## Pull, step by step

1. Check that the snapshot's manifest hashes to the `content_hash` the
   server gave. A server that sends a mismatched pair is not trusted with
   the save.
2. `begin_replace`, then download each file through a `VerifyingWriter`.
   It counts and hashes the bytes, and fails at `close()` if they aren't
   exactly what the manifest promised. Any failure aborts before commit.
3. `commit_replace`.
4. Scan again and ack the hash of what is actually stored, not the hash
   that was meant to be written. If the filesystem changed anything, the
   server will not record the device as in sync.

Push is the same as in Go: upload the blobs the plan lists, then commit.
If the commit answers `missing_blobs`, upload those and commit once more.
A `retry` error restarts the whole sync, at most three times.

## Testing

```sh
cd console/core
cmake -S . -B build && cmake --build build
cd build && ctest
```

The native build turns on AddressSanitizer and UBSan, and uses
`-fno-exceptions -fno-rtti` like the console builds. Two test suites run:

- `core_test`: SHA-256 vectors, the manifest test vector shared with
  `internal/manifest`, path rules, JSON edge cases, HTTP framing, and the
  folder store's swap and crash recovery.
- `interop` runs `go test ./test/coreinterop`. It starts the real server
  in-process, pairs `tsv-core` (the engine as a command-line tool) and the
  Go engine as two devices, and syncs one save back and forth between
  them. It checks that the bytes on disk match after every step, and that
  a conflict overwrites neither side. The file names are chosen to expose
  sort-order or encoding disagreements.

`tsv-core` is useful on its own for poking at a server:

```sh
tsv-core pair http://server:8420 my-test
tsv-core sync http://server:8420 tsv_... switch:0100F2C0115B6000 switch:<user> ./acct ./dev
```

## Limits

- No HTTPS yet. The consoles would need a TLS stack: mbedTLS on the
  Switch, and on the Wii U either the system's NSSL or mbedTLS. Until
  then, run the server on the home network, or reach it over a VPN such
  as Tailscale on the PC side.
- Files are read whole from the save in 32 KiB pieces and streamed to the
  server, so memory use doesn't grow with save size. JSON responses are
  capped at 8 MiB, which fits a manifest of the maximum 10,000 entries.
