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

The page asks GitHub for the latest published release
(`api.github.com/repos/bulgadev/crossaver/releases/latest`) and lists its
files by platform, using the file names in
[releasing.md](releasing.md#whats-built). A file it doesn't recognise
isn't shown.

- The answer is kept for an hour, so the page costs GitHub at most one
  request an hour. Unauthenticated, GitHub allows 60.
- If GitHub fails, the last answer stays, and it tries again in five
  minutes.
- With no release, or while the repository is private, GitHub answers
  404 and the page says there's no release yet.
- If GitHub fails before any answer, the page says so and links the
  releases page.

A new kind of release file needs a line in `assetKinds` in `home.go`,
or it won't appear.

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
no row of three feature cards, no gradients, no animation, and the
panel's own fonts and blue.
