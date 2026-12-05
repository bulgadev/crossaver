# Running a hosted transaver

Researched 2026-12-05. The goal is to run transaver as a hosted service,
so anyone can use it without a server, while the same code stays easy to
self-host. This page lists what changes, what it costs, and the risks.

## What the current design assumes

The code was built for one household:

- One admin token for the panel. Players are labels, not accounts.
- Blobs are shared server-wide, so any paired device can fetch any blob
  whose hash it knows (see [../security.md](../security.md)).
- Plain HTTP is acceptable because the server is on the home network.
- Local disk for blobs, SQLite for the rest.

A hosted service breaks every one of these.

## What has to change

| Area | Today | Hosted |
|---|---|---|
| Identity | admin token | user accounts: email with a magic link or code, passkeys once enrolled. Self-host keeps the same system, with the first account as owner. |
| Tenancy | one household | account → players → devices. Every query is scoped by account. |
| Blobs | global by hash | scoped per account. A blob is fetchable only through a snapshot the caller can read, and `HEAD` doesn't reveal other accounts' content. Dedup can still happen in storage, as long as it's invisible through the API. |
| Transport | HTTP on the LAN | HTTPS only. The consoles need TLS (see below). |
| Storage | local disk | the same interface, plus S3-compatible storage. |
| Limits | none | per-account quotas, rate limits on pairing and login, request size limits (these exist already). |
| Database | SQLite | SQLite still works for one server. Litestream-style continuous backup to object storage covers durability. Postgres only if we ever need several app servers. |
| Ops | none | backups, monitoring, an incident path, a status page later. |

## TLS on the consoles

This is the hard requirement that the hosted service creates. Without it,
tokens and saves cross the internet in the clear.

- **Switch**: devkitPro ships mbedTLS as a portlib. The core's
  `Transport` interface already isolates HTTP, so a TLS transport slots
  in beside `SocketTransport`. It needs a CA bundle on the SD card or
  embedded in the app, and the console clock has to be roughly right for
  certificate dates.
- **Wii U**: either the system's NSSL (wut has `nsysnet/nssl.h`), or
  mbedTLS. The system's root certificates are old, so a bundled CA set is
  safer.

Self-hosters on a LAN can keep plain HTTP. The hosted service requires
HTTPS.

## Storage costs

Saves are small: most are under a few MB, and history adds up slowly
because unchanged files are stored once. Rough prices as of late 2026,
from secondary sources (check the vendors' pricing pages):

| Provider | Storage | Egress |
|---|---|---|
| Backblaze B2 | about $6–7 per TB-month | free through partner CDNs. Direct downloads are free up to 3× the stored amount, then $0.01/GB. |
| Cloudflare R2 | about $15 per TB-month | free |

Even generous use (10,000 users × 50 MB of history = 500 GB) costs
single-digit dollars a month in storage. The server itself, plus email
delivery for magic links, will cost more than the storage.

## Public API

People want to integrate it with their own sites, for example a game
site that shows or offers saves. The device API is the wrong surface for
that. It's built around one save on one device. A separate, documented
API for people and apps:

- **Personal access tokens** with scopes (`saves:read`, `saves:write`,
  `devices:read`) and an optional expiry. You create and revoke them in
  the panel, and each one names its purpose.
- **OAuth apps**, later, so a third-party site can ask a user for access
  without the user pasting a token. Keeping app grants separate from
  personal tokens means revoking one app doesn't break anything else.
- **Webhooks**, later: `snapshot.created`, `conflict.opened`, signed with
  HMAC.
- Endpoints follow the panel's nouns: games, snapshots, devices.
  Uploading takes a zip or files plus the snapshot you based it on, and
  goes through the same sync rule. A stale upload becomes a conflict
  instead of an overwrite.
- An OpenAPI description, with the docs generated from it.

## Legal and trust

- **Nintendo** has gone after decryption and circumvention (the Yuzu suit
  in 2024, settled) and game distribution (1fichier in 2025). No case
  against a save backup or sync tool was found. transaver never touches
  keys, ROMs or game files, and should never accept them. Uploads should
  reject anything that looks like a game dump (by size and file type).
- **Trademarks**: say "works with Nintendo Switch", but don't use
  Nintendo's logos and don't put "Switch" in the product's name. Add a
  "not affiliated with Nintendo" line.
- **Privacy**: account email, device names, save files, IPs in logs. A
  hosted service needs a privacy policy, data export, account deletion
  that really deletes, and a stated data location (GDPR for EU users).
- **Terms**: what we keep, for how long, and what happens if we shut
  down. The self-host path is the honest answer to the last one: export
  everything and run it yourself.

## Self-host and hosted: one codebase

The hosted service is the same binary with settings:

- `TRANSAVER_MODE=single` for self-hosting: first-run owner setup,
  registration closed by default, local disk.
- `TRANSAVER_MODE=multi` for hosting: open registration, quotas, S3
  storage, email delivery.

Accounts, scoped blobs, HTTPS and the public API benefit self-hosters
too. Nothing should be hosted-only except billing, if there ever is any.

## Sources

- Storage pricing: [Upstash on B2](https://upstash.com/blog/backblaze-b2-pricing-explained-2026),
  [Upstash on R2](https://upstash.com/kb/cloudflare-r2-pricing-in-2026-storage-operations-and-real-monthly-bills),
  [tech-insider comparison](https://tech-insider.org/cloudflare-r2-vs-s3-vs-backblaze-b2-2026),
  [R2 calculator](https://r2-calculator.cloudflare.com/)
- API tokens: [Stack Overflow blog on API auth](https://stackoverflow.blog/2021/10/06/best-practices-for-authentication-and-authorization-for-rest-apis/?cb=1),
  [SSOJet on PAT vs OAuth](https://ssojet.com/blog/pat-vs-oauth-b2b-saas-api-authentication-decision-guide.md),
  [Zapier on webhooks](https://zapier.com/blog/api-best-practices.md)
- Nintendo: [Yuzu suit filing](https://s3.documentcloud.org/documents/24444407/nintendo-sues-yuzu-emulator.pdf),
  [Tom's Hardware](https://www.tomshardware.com/video-games/console-gaming/notoriously-litigious-nintendo-sues-maker-of-yuzu-switch-emulator-alleges-it-facilitates-piracy-at-a-colossal-scale),
  [Android Authority on 1fichier](https://androidauthority.com/nintendo-1fishier-shutdown-3532308)
