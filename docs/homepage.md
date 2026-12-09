# Homepage

The public server shows a page about crossaver at `/` to anyone who
isn't signed in, and a downloads page at `/download`. Other servers
don't: their `/` goes straight to sign-in, as before.

## Turning it on

Set `CROSSAVER_HOMEPAGE` to any value, or pass `-homepage`. Then:

| Path | Signed out | Signed in |
|---|---|---|
| `/` | the homepage | the games list |
| `/download` | the latest release's files | the same |
| `/robots.txt` | allows everything, names the sitemap | |
| `/sitemap.xml` | `/` and `/download`, from `CROSSAVER_URL` | |

A server with no owner still sends `/` to setup. The panel's own pages
carry `<meta name="robots" content="noindex">` on every server, so
search engines only list the homepage and the downloads page.

When `CROSSAVER_REGISTRATION=open`, the homepage's main button is
"Create an account". While it's closed, the page says the server can be
used once sign-ups open, and the main button is Downloads.

The code is `internal/server/home.go` and `home.templ`. The CSS,
the white logo for the blue band, the screenshot and the link-preview
image (`card.png`, 1200×630) are in `internal/server/static/home/`.

## The downloads page

`/download` has a short top, with a "Download for …" button for the
visitor's system, then one card per platform: Windows, macOS, Linux,
Nintendo Switch, Wii U, and your own server. Each card has its picture,
who it's for, its files, what to do after downloading, and what hasn't
been tried yet. The button is picked by `static/home/download.js` from
the browser's user agent. It stays hidden without JavaScript and on
phones, and the cards list every file either way.

The files come from two places:

- **This server's downloads folder**, set with `CROSSAVER_DOWNLOADS`
  (or `-downloads`). It holds release files named as in
  [releasing.md](releasing.md#whats-built), plus `SHA256SUMS` and a file
  named `version`, whose contents and date are shown at the top. They're
  served at `/download/files/<name>`. Only names the page recognises are
  served, so anything else in the folder stays private.
- **The latest GitHub release**, for any platform with nothing in the
  folder. Those cards say which version their files are from.

When every platform has files in the folder, GitHub isn't asked at all.
Otherwise the page asks in the background and never waits for it:

- An answer is kept for an hour, so the page costs GitHub at most one
  request an hour. Unauthenticated, GitHub allows 60.
- If GitHub fails, the last answer stays. With no earlier answer, it
  tries again in five minutes.
- With no release, or while the repository is private, GitHub answers
  404.

A card with no files says "No build yet". The code is
`internal/server/downloads.go`. A new kind of release file needs a line
in `assetKinds`, or it won't appear.

On the public server, `~/crossaver-host/publish-downloads.sh` builds the
files from the committed code and fills the folder (see
`~/docs/crossaver.md`).

### Pictures

Official marks where their owners are relaxed about download pages
using them: the Windows logo (`windows.svg`), Tux by Larry Ewing
(`tux.svg`, from Wikimedia Commons, credited as he asks), and the Docker
whale (`docker.svg`, from Simple Icons). Apple and Nintendo are quick to
act against their marks, especially near homebrew, so macOS, the Switch
and the Wii U get plain line drawings of the hardware instead
(`mac.svg`, `switch.svg`, `wiiu.svg`).
Each card picture has its height in the HTML as well as in the
stylesheet, so it stays small if the stylesheet doesn't load.

## Caching

Cloudflare tells browsers to keep anything without a `Cache-Control`
for four hours, which once left a visitor with the old `home.css` and
giant pictures. So the server sets it on everything under `/static/`.
Pages link stylesheets and scripts through `staticURL`
(`internal/server/static.go`), which adds a hash of the file, such as
`home.css?v=6b3020e25657`. Those URLs are kept for a year, and a
changed file gets a new one. Anything linked without the hash, mainly
pictures, is sent with an hour, which Cloudflare raises to its four
hours on the public server. So a changed picture should get a new file
name, and any new stylesheet or script should be linked through
`staticURL`.

## The screenshot

`static/home/panel.png` is the real panel, taken with headless Chrome at
560 px wide and twice the pixel density, so it stays readable in the
homepage's right column. It shows a demo account where a Switch and a
Steam Deck both played since their last sync. To retake it, seed a
throwaway server with that state through `internal/store` (pair two
devices, commit a base from one, ack it on the other, then commit a
different save from each), and run:

```sh
google-chrome --headless=new --hide-scrollbars --force-device-scale-factor=2 \
  --window-size=560,700 --screenshot=panel.png http://127.0.0.1:PORT/games/1
```

`card.png` is the band colour, the logo, the heading and that
screenshot, made the same way from a small HTML file.

## Writing

The homepage is the first thing most people read about crossaver, so it
follows [design.md](design.md#writing) and these rules too. They come
from what makes text read as machine-written: Wikipedia's
[Signs of AI writing](https://en.wikipedia.org/wiki/Wikipedia:Signs_of_AI_writing),
the measured word excess in Kobak et al.
([arXiv 2406.07016](https://arxiv.org/abs/2406.07016)) and Juzek and Ward
([arXiv 2412.11385](https://arxiv.org/abs/2412.11385)), and the
catalogue at [tropes.fyi](https://tropes.fyi/directory).

- Say what happens, with names. "Keep going in Eden on your PC" says
  more than any adjective.
- Say what doesn't work yet, plainly. The table under the screenshot
  says which pieces haven't run on a console.
- Call it crossaver every time. Not "the tool", "the platform" or "the
  solution".
- Vary sentence length. A long one, then a short one is fine.
- No colon inside running text, no em or en dashes, no curly quotes and
  no arrows.
- None of these shapes: "it's not X, it's Y", "not just X but Y",
  "whether you're X or Y", "say goodbye to", a question answered right
  away ("The result?"), a trailing "…, making it easier", or a slogan of
  three adjectives.
- None of these words: delve, seamless, robust, effortless, unlock,
  unleash, elevate, empower, leverage, harness, game-changer,
  cutting-edge, revolutionize, supercharge, pivotal, crucial,
  meticulous, testament, tapestry, landscape, realm, "serves as",
  "stands as", "boasts", "Additionally".

`TestPublicPagesWording` in `home_test.go` renders both pages, with
sign-ups open and closed, and fails on the colons, dashes, quotes and
words above. Code, commands and paths (`<code>`, `<pre>`) are skipped.

The same goes for the look: the real product instead of illustrations,
no row of three feature cards on the homepage, no gradients, no animation, and the
panel's own fonts and blue.
