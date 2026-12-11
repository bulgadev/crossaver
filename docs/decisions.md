# Decisions

The choices that shape the code, and why they were made. Each one says
what would make us revisit it.

## Our own server, not a RomM client

[RomM](https://github.com/rommapp/romm) already syncs emulator saves, and
building only the console clients for it was an option. We didn't:
requiring a full ROM library server just to sync saves is a heavy ask,
and RomM's API would change under us. So crossaver has its own small
server, protocol and sync engine.

We still borrow knowledge: switchbrew, the emulators' own source, and
[argosy-sigil](https://github.com/rommapp/argosy-sigil) for save
layouts. [emulators.md](emulators.md) cites where each fact came from.
None of it is linked into the code.

The server is the easy part. The effort goes into the console clients
and into never losing a save.

## One C++ sync engine for both consoles

The Switch and the Wii U share a C++17 engine (`console/core`): the
protocol, manifests, hashing and the sync steps. It builds natively too,
and a test runs it against the real Go server next to the Go engine,
comparing files on disk after every step
([console-core.md](console-core.md)). Bugs get caught on a PC, not on a
console.

## A Switch app before a sysmodule

A sysmodule could sync each time a game exits, with nothing to open.
It's also harder to get right, and a crashing sysmodule takes the
console down with it. The app comes first, proves the save writes
on hardware, and the sysmodule can reuse all of it.

## Plain HTTP and JSON, one round trip per decision

A device sends what it has and what it had last time, and the server
answers with one action ([sync-rule.md](sync-rule.md)). The consoles
stay simple, and every decision is made in one place that's easy to
test. No gRPC or WebSockets: TLS and memory are tight on both consoles.

## One binary for hosted and self-hosted

The public instance at crossaver.bulgaaw.com runs the same server as a
home install, with different settings. There's no hosted-only code
path, so self-hosters get everything. Even the homepage is a setting
([homepage.md](homepage.md)).

## Passwords first, passkeys optional

People sign in with an email and password by default, with Google,
GitHub, emailed sign-in links and passkeys as alternatives. Passkeys
require HTTPS and platform setup that trip up everyday users and local
LAN installs, so they stay opt-in under Settings
([security.md](security.md#accounts-and-signing-in)).

## Sync when an emulator closes, without watching folders

Saves only change while an emulator runs, and syncing then would race
the emulator's own writes. So the PC agent waits for the emulator to
close and syncs once, plus a slow check in case it missed one.

## The panel as a full client

Everything a device can do, the panel can do from a phone: upload a
save, download it for another emulator, resolve a conflict, restore an
old version ([transfer.md](transfer.md)). It's server-rendered with
htmx, so there's no frontend build and pages stay fast on cheap phones.

## Android folders through mounts, not a filesystem field

Eden and Dolphin keep their data in app-private storage and share it
through their own DocumentsProviders, which no file path reaches. Rather
than give every layout and save a filesystem to carry around, the layouts
and savefs call `internal/vfs`, which mirrors the `os` calls they use. A
picked document tree is mounted under a virtual path, and the app serves
it through the Storage Access Framework
([android-app.md](android-app.md#how-the-app-reaches-folders)). On a PC
nothing is mounted, so every call goes straight to `os`.

## No code signing for now

Signing for macOS and Windows costs money every year. The downloads are
unsigned, the README says which warning each OS shows and how to get
past it, and `SHA256SUMS` is on every release
([releasing.md](releasing.md#signing)).

## No HTTPS on the Wii U yet

The Wii U's mbedTLS build gets its randomness from the system clock,
which isn't good enough for encryption keys. Until the plugin has a real
source of randomness, it speaks plain HTTP, which is fine on a home
network and not for a public server
([wiiu-plugin.md](wiiu-plugin.md#https)).
