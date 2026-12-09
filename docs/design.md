# Panel design

The homepage and the downloads page have their own rules on top of
these, in [homepage.md](homepage.md).

The rules every panel screen follows. The reasons are in
[research/ux.md](research/ux.md) and
[research/clarity.md](research/clarity.md). The look is "plain utility":
dense, quiet and table-first, close to a code-hosting site's settings
pages.

## Vocabulary

One word per concept, everywhere on screen. Internal names stay in the
code, the API and these docs.

| In the code | On screen | Notes |
|---|---|---|
| account | account | The thing you log in to. |
| player | player | A person whose saves are kept. Hidden while an account has only one player. |
| line | game | "Pikmin 4", for one player. Never "line". |
| snapshot | version | "Use this version", "Download this version". |
| head | current save | "This is the current save." |
| profile | profile | A user on a device: a Switch user, an Eden profile. First mention on a page: "profile (a user on this device)". |
| conflict | needs a choice | The heading says what to do: "Choose which save to keep". The word "conflict" is only in docs and the API. |
| pair / pairing | link / linking | "Link a device", "Unlink". |
| revoke | unlink | |
| content hash, manifest | details | Behind a "Details" toggle, never in a table column. |
| push / pull | "sent from" / "sent to" | "Sent from Ana's Switch". |
| origin | the version's first line | The device and profile, or "Chosen in the panel", "Earlier version used again", "Uploaded in the panel", "Uploaded with an access token". |

Buttons name their result: "Keep the Switch save", "Use this version",
"Link the device". Not "OK", "Submit", "Keep this" or "Confirm".

## Less on screen

Every line of text and every control has to change what someone does
next; if it doesn't, it goes. Explanations that only matter once belong
in the docs, not on every visit. In practice:

- No intro paragraphs under headings that only restate the heading.
- One way to see a state: a game that needs a choice has a tag in the
  list, not also a banner above it.
- Rare actions are links, or live behind Details, not buttons on every
  row.
- Column headers only where a column isn't obvious from its content.

## Writing

- Sentence case everywhere. No title case, and no capitals for emphasis.
- Say what happened, with the device: "Ana's Switch sent 3 changed
  files, 1.2 MB".
- Errors: what happened, then what to do. No codes. "That code has
  expired. Codes last ten minutes. Start linking again on the device."
- Empty states: why it's empty, and the one next step.
- No exclamation marks, no "Oops", no "seamless", no emoji.

## Times

- In history lists, use absolute times: "today 18:42", "yesterday
  21:10", "28 Nov", and "28 Nov 2025" outside the current year.
- For a single recency fact ("last synced", "last seen"), use relative
  times: "5 minutes ago", "3 days ago".
- Always use `<time datetime="…" title="Sat 6 Dec 2026, 18:42">`, so the
  exact time is a hover or a long-press away.

## Status

Only two states are marked:

| State | Look |
|---|---|
| Needs a choice | Amber background, warning icon, words |
| Problem (device unlinked, upload failed) | Red text, error icon, words |

Everything healthy is plain grey text: "In sync", "Synced 5 minutes
ago". Colour never carries meaning on its own.

## Tokens

```css
--bg:        #ffffff;   /* page */
--bg-subtle: #f6f7f9;   /* sidebar, table headers */
--line:      #e3e6ea;   /* borders, dividers */
--text:      #1b1f24;
--text-2:    #59616c;   /* secondary text; 6.3:1 on white */
--accent:    #1f5fd6;   /* links, primary buttons; 5.7:1 on white */
--warn-bg:   #fff9ec;  --warn-line: #e6b44c;  --warn-text: #7a5200;
--danger:    #b42318;
--radius:    6px;       /* controls */
--radius-lg: 8px;       /* boxes */
```

- Type: IBM Plex Sans for text, IBM Plex Mono for ids and sizes. The
  fonts are served from `/static`, never from a font CDN, so self-hosted
  servers make no third-party requests.
- Base size 14 px, line height 1.5. Headings 26/15 px, weight 600.
- Spacing on a 4 px grid. Table rows 36 px or more, buttons 36 px.
  Buttons that are the main action on touch screens are 44 px.

## Layout

- A sidebar holds Games, Devices and Settings (Access tokens joins when
  it exists), with the account at the bottom. Upload is a button on each
  game's page, since an upload is always for one game. Below 720 px it
  becomes a top bar with a menu, which works without JavaScript.
- Content has a max width of 1040 px.
- Tables: at most five columns. Text is left-aligned, sizes
  right-aligned, and actions go last, as words. Below 720 px, each row
  becomes a two-line item.
- One primary (filled) button per view. Everything else is outlined or a
  link.

## Components

- **Choice box**: for a game that needs a choice. It's an amber box with
  one row per side, showing the device, the time played since the last
  sync, what changed, and when. Each row has a "Keep the … save" button.
  Under it: "The other save stays in the history."
- **Undo bar**: after any change that can be undone, a bar at the top
  says what happened, with an "Undo" button. "Pikmin 4 now uses the
  Switch save. Undo". Undo makes the other save current again, so it is
  itself a new version, and devices get it on their next sync.
- **Details toggle**: a `<details>` element holding ids, hashes and file
  lists.
- **Code box**: link codes in Plex Mono at 28 px, with a QR code next to
  them.

## Checks before merging a panel change

1. Does every screen use only words from the vocabulary table, and
   nothing that "Less on screen" would cut?
2. Does every button say what it does?
3. Is there an empty state, and does it offer the next step?
4. Does it work at 360 px wide?
5. Does all text pass 4.5:1 contrast?
