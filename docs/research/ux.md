# UX: what makes save sync pleasant, and what makes it scary

Researched 2026-12-05. This looks at how existing tools handle the moments
that matter in save sync. Where a claim comes from a vendor blog or forum
posts, not research, it says so. Sources are listed at the end.

## The moments that matter

A save-sync tool is invisible when it works. People only look at it in
five moments, and the design is mostly about those:

1. **Setup.** Linking a device. This happens once per device, often with
   a controller in hand.
2. **"Did it work?"** After playing, the person wants to know the save is
   safe.
3. **Conflict.** Two devices both made progress. This is the moment of
   fear.
4. **Recovery.** "I overwrote my save." They need to get an old version
   back.
5. **Moving a save by hand.** The device has no client: a phone emulator,
   a friend's PC, an exported file.

## What other tools do

### Steam Cloud: the cautionary tale

Steam's conflict dialog shows the local and cloud copies with their
last-modified times, and flags the newer one. Years of forum threads show
how this fails:

- Both copies can show the same date, which gives no basis for a choice
  (a Witcher 3 player saw two copies both dated May 8, 2021).
- A fresh install's empty save is "newer" than real progress, and a wrong
  system clock makes old files look new. Third-party guides warn about
  both.
- People report picking "local" and still losing months of progress.
- The common advice is to back up the folder by hand before clicking
  anything. The tool has lost the user's trust at that point.

**Lesson:** timestamps alone are not a basis for a decision. Show *what
happened*: which device, how long after the last sync, and what changed.
Make any choice reversible, so the decision isn't frightening.

### Xbox (PlayFab): one decision, not many

Microsoft's game-save guidance for developers argues against prompting
per file. "Prompting for each conflicting atomic unit separately makes
conflict resolution overwhelming". It asks for one choice: keep this
device's save or the cloud's. This is the one primary-source UX argument
found, and it matches how crossaver treats a save: one manifest, one
choice.

### Ludusavi: honest, but manual

Ludusavi (MIT, Rust, cross-platform GUI) does cloud backup through
rclone. If local and cloud differ at the start, it "will warn you about
the conflict and leave the cloud data alone" until the user uploads or
downloads by hand. That's safe, but it doesn't run in the background,
and rclone setup is a hurdle. Reviews praise it as friendly and its
detection of game folders. None of them describe it as effortless.

### EmuDeck CloudSync: where the rough edges are

EmuDeck syncs emulator saves through rclone, and the Windows version is
marked early access. The common complaints: setup hanging with some
providers, conflicts when sync is switched off and on across machines,
and a missing rclone binary. A related tool (arklone) overwrites the
cloud copy on every write, and its author tells users to keep extra
backups. In the threads, people end up recommending Syncthing instead.

**Lesson:** a sync tool built on a generic file-sync layer inherits that
layer's setup pain and its lack of save awareness. Being save-aware (one
history per game, a real conflict model) is the gap we fill.

### RomM: the web-first comparison

RomM (AGPL-3.0) is the closest web-first project: a self-hosted ROM
library with in-browser play and "conflict-aware save and state syncing".
A hands-on review notes that saves made in the browser stay on the server
until device sync is set up, and calls the sync engine "the hard part of
the problem". Reviews name self-hosting effort as the main trade-off.

**Lesson:** people want one place in a browser where their saves live.
They also want not to run a server, which supports a hosted option.

### Device linking: the TV pattern

The standard pattern from streaming apps (RFC 8628, the OAuth device
grant) is: the device shows a short code, and you enter it at a URL on
your phone. Practices from vendor docs (ViewLift, Auth0, SoundCloud,
Appwrite, Descope):

- Put the code in the URL as well (`/link?code=K7QM4XPR`) and show it as
  a **QR code**. Scanning means no typing at all. RFC 8628 calls this
  `verification_uri_complete`.
- The device screen **updates by itself** once the code is approved. No
  "press A to continue".
- Codes expire, so the expired state needs a clear next step, not a
  generic error. ViewLift's sample "Error in fetching code. Please try
  again later." is an example of what not to write.
- If the person isn't logged in, the link page asks them to log in, then
  continues to the approval. It doesn't drop them on the home page.

### Undo instead of confirmation

NN/g reserves confirmation dialogs for actions that can't be undone, and
warns that routine prompts train people to click through them. Even NN/g
concludes that "an even better design would provide the user with the
opportunity to undo". Smashing Magazine (2024) and Andy Matuschak's notes
argue the same.

crossaver never deletes a snapshot. Every restore and every conflict
choice can be undone, so the panel can act immediately and offer
**Undo**, instead of asking "Are you sure?".

## Moving saves without a client

For the web-only path, this is the feature that has to be great.

**Uploading.**

- A folder picker (`<input webkitdirectory>`) works in Chrome, Edge and
  Firefox on desktop and Android. Safari on iOS supports it from 18.4,
  though compatibility tables disagree about earlier versions, so test on
  a device. Browsers without it ignore the attribute, so a plain file or
  zip input is the fallback.
- The File System Access API (read and write folders directly) is
  Chromium-only. Firefox and Safari oppose it on security grounds. It's
  fine as a bonus, but can't be the main path.
- Zips are what people already have. JKSV's WebDAV export only produces
  zips, and Android emulators export through their own menus. Accept a
  zip, a folder or loose files, and **work out the layout from the
  structure**: a JKSV zip, an Eden `nand/.../<UID>/<TID>` folder, a Cemu
  `user/<id>` folder.
- **Show what will change before applying it**: files added, changed and
  removed, and sizes. Then apply, with Undo. That's the same push rule as
  a device, so uploading over newer progress becomes a conflict, not an
  overwrite.

**Downloading.** Offer "Download for…" with a target (Eden, Ryujinx,
Cemu, JKSV, SaveMii, a plain folder). Each gives a zip laid out for that
target, plus one sentence saying exactly where to put it. On Android, the
saves live under `Android/data/<emulator>/files/nand`, which scoped
storage hides. Most people will go through the emulator's own "Manage
save data" import, so that's what the instructions point to.

## Logging in

For a hosted service used now and then, vendor sources (all of which
sell auth products, so treat them as directional) converge on a pattern:

- New users: the fewest decisions. Email plus a **magic link** or code.
- Returning users: a **passkey** once enrolled. It's faster and resists
  phishing. Magic links are relayable, so they're weaker.
- The magic link stays as the recovery path when a passkey's device is
  lost.

No independent conversion study comparing the two was found.

For self-hosting, a first-run setup that creates the owner account
should replace "copy the admin token from the logs".

## Not looking like a template

Design articles (not research, and some written by vendors) agree on
what makes a web app look generic:

- the indigo or purple gradient, glass cards, a centred hero over three
  identical cards;
- Inter or system fonts everywhere, the same corner radius on every
  element, uniform spacing and density;
- emoji used as icons;
- vague copy such as "Seamlessly sync your gaming journey".

And on the fixes:

- **A concrete reference, not adjectives.** "Like Linear" or "like a
  Game Boy cartridge label" is a direction. "Modern" is not.
- **Design tokens named by role** (`--accent`, `--danger`), so the palette
  doesn't drift back to defaults.
- **Real content.** Real game names, real file sizes, real device names in
  every screen and screenshot, including empty states.
- **Density that varies with purpose.** A history list is dense, and the
  link page is spacious.
- **Copy written by a person**: short, specific, describing what happened
  ("Switch pushed 2 files, 14 KB, 3 minutes ago").

The research suggests a process more than a style: pick the direction
first, write it down as tokens and rules, and test every screen against
real data.

## Principles for crossaver

From the above:

1. **Say what happened, not just when.** "Played on Switch for about
   40 minutes after the last sync" beats a timestamp.
2. **One decision per game.** Never per file.
3. **Everything is reversible, so act now and offer Undo.** Keep
   confirmations for the irreversible: deleting an account, revoking a
   token.
4. **No typing on a controller.** A QR code, a prefilled link, and an
   automatic continue.
5. **The browser is a full client.** Upload anything, see what will
   change, download in the shape the target needs.
6. **Quiet when healthy, loud when not.** No notification for "in sync".
   A conflict is shown on every surface until it's resolved.
7. **Every empty state teaches the next step**, with real examples.
8. **Write like a person.** Short sentences, concrete nouns, no hype.

## Sources

- Steam conflict reports: [Witcher 3 / Elden Ring threads](https://steamcommunity.com/app/1245620/discussions/0/3183486955459079928/),
  [Dragon's Dogma 2](https://steamcommunity.com/app/2054970/discussions/0/4352240624602294684),
  [AnandTech forum](https://forums.anandtech.com/threads/steam-the-save-file-on-your-local-pc-differs-from-the-one-on-the-steam-cloud.2280993/post-34192661),
  [guide on misleading timestamps](https://www.positioniseverything.net/how-to-fix-steam-cloud-sync-conflicts-and-recover-a-missing-save/)
- Xbox PlayFab: [Game saves: conflicts](https://devdocs.xbox.com/services/playfab/player-progression/game-saves/conflicts)
- Ludusavi: [cloud backup docs](https://docs.rs/crate/ludusavi/0.31.0/source/docs/help/cloud-backup.md),
  [GamingOnLinux](https://www.gamingonlinux.com/2021/02/ludusavi-seems-like-a-pretty-good-open-source-game-save-backup-tool),
  [gHacks](https://www.ghacks.net/2021/03/31/ludusavi-is-an-open-source-cross-platform-game-save-backup-manager/)
- EmuDeck: [CloudSync](https://emudeck.github.io/cloudsync),
  [Windows cloud sync](https://emudeck.github.io/emudeck-application/windows/cloud-sync-on-windows),
  [arklone](https://github.com/ridgekuhn/arklone-retropie)
- RomM: [repository](https://github.com/rommapp/romm),
  [first look](https://www.juanvasquez.dev/blog/first-look-at-romm/),
  [iTechGuides review](https://www.itechguides.com/products/romm/)
- Device linking: [RFC 8628](https://rfc-editor.org/rfc/rfc8628),
  [ViewLift](https://docs.viewlift.com/docs/activate-on-tv-apps),
  [SoundCloud](https://developers.soundcloud.com/blog/remote-device-sign-in),
  [Appwrite](https://appwrite.io/docs/products/auth/oauth-server/device-flow),
  [Descope](https://www.descope.com/learn/post/device-authorization-flow),
  [Frontegg pitfall](https://developers.frontegg.com/ciam/guides/authentication/credentials/device-flow)
- Undo vs confirm: [NN/g](https://www.nngroup.com/articles/confirmation-dialog/),
  [Smashing Magazine](https://www.smashingmagazine.com/2024/09/how-manage-dangerous-actions-user-interfaces),
  [Andy Matuschak](https://notes.andymatuschak.org/zXH4ASvHNz488hCNgrBjQJK)
- Uploads: [caniuse webkitdirectory](https://caniuse.com/input-file-directory),
  [WebKit bug 271705](https://bugs.webkit.org/show_bug.cgi?id=271705),
  [File System Access API](https://caniuse.com/native-filesystem-api),
  [web-features explorer](https://web-platform-dx.github.io/web-features-explorer/features/file-system-access)
- JKSV: [repository](https://github.com/J-D-K/JKSV),
  [setup guide](https://switch.hacks.guide/homebrew/jksv)
- Android saves: [Joey's Retro Handhelds](https://www.joeysretrohandhelds.com/resources/where-to-find-save-files-for-every-emulator-and-custom-firmware/),
  [Jean Galea](https://jeangalea.com/backup-android-retro-gaming/)
- Login: [1Password](https://blog.1password.com/passkeys-vs-magic-links-differences),
  [MojoAuth](https://mojoauth.com/blog/login-success-rates-passkeys-otp-magic-links-passwords) (a vendor; it states that its numbers are proxies)
- Generic look: [prg.sh](https://prg.sh/ramblings/Why-Your-AI-Keeps-Building-the-Same-Purple-Gradient-Website),
  [Taste Profile](https://tasteprofile.io/blog/why-ai-generated-ui-looks-generic),
  [Rottoways](https://rottoways.com/blog/ai-generated-website-looks-generic),
  [Joshua Snoddy](https://www.joshuasnoddy.com/blog/make-ai-built-site-not-look-ai/)
