# Keeping a dense panel clear

Researched 2026-12-06. The panel uses the "plain utility" look: tables,
small type, little decoration. Dense layouts are fast for people who know
the tool, and confusing for people who don't. This page collects what's
known about keeping them clear. The rules that come out of it are in
[../design.md](../design.md).

## Words

The biggest risk isn't the layout but the vocabulary. transaver's code
talks about lines, snapshots, heads, bases, profiles and manifests, and
none of these should reach the screen.

- NN/g's second heuristic: use "words, phrases, and concepts familiar to
  the user, rather than internal jargon". Terms that are clear to the
  team often aren't to users. Their fix for unavoidable terms is to give
  the full phrase and what it means before any short form.
- GOV.UK makes plain English mandatory, aims for common words a
  nine-year-old would know, and explains every unusual term. HMRC's
  button guidance: the label describes the task ("Claim now"), not a
  generic action.

**Consequence:** a fixed vocabulary, written down once, and enforced in
review. Each internal concept gets one user-facing word. A button names
its result ("Keep the Switch save", not "Keep this" or "OK").

## Tables

NN/g on data tables:

- Tables beat cards for comparison, because adjacent values can be
  compared without moving the eyes much or holding details in memory.
- People do four things with tables: find matching records, compare
  them, look at one row, and act on rows.
- Two principles: people always know what they're looking at (clear
  headers, and headers that stay visible), and the values they care about
  sit next to each other.
- On phones: keep the header fixed, and let people choose which fields
  they see.

Practitioner guidance (not NN/g): left-align text and right-align
numbers, so sizes line up for comparison.

**Consequence:**

- Few columns, ordered by importance.
- Actions at the end of the row, named in words.
- No column that needs a glossary (hashes go into a details view).
- On phones, a table becomes a list of rows. Each row keeps the two most
  important values, and the rest are one tap away.

## Times

Design systems agree (GitLab, Cloudscape, PatternFly, Close, PostHog):

- Relative labels ("3 hours ago") are best for recent events. The exact
  time must always be reachable (a tooltip, or a tap on touch screens).
- Relative labels hide the gap between events. In a list where order and
  spacing matter, absolute times read better.
- Close shows relative times for the first hour, then clock times, then
  dates.

**Consequence:** in a game's history, which is a sequence where the gaps
matter, use absolute times ("today 18:42", "yesterday 21:10",
"28 Nov"). In "last synced" and "last seen", which are single facts
about recency, use relative times. Every time carries the full date and
time in a `<time>` element's `title` and `datetime` attributes.

## Status

- NN/g's visual-indicators study: indicators that combine colour and an
  icon beat text alone, by about 37% on phones.
- KDE, Dynatrace, Carbon and WCAG 1.4.1: never use colour alone. Pair it
  with an icon, a shape or text.
- Carbon: don't use a status indicator when no action is needed and the
  state isn't important. Plain text is enough.

**Consequence:** only two states get an indicator:

- **needs a choice** (amber, an icon and words);
- **a problem** (red, an icon and words).

"In sync" is plain grey text with no badge. Quiet when healthy, as the
UX principles in [ux.md](ux.md) already say.

## Errors

NN/g's error message guidelines: human-readable language, a precise
description of what went wrong, constructive advice that fixes the
problem at low cost, and no blaming the user.

**Consequence:** every error says what happened and what to do next, in
one or two sentences. No error codes on the screen. They go in the
server log and the API.

## Empty states

NN/g: empty states are common in apps that aren't set up yet. They should
communicate status, teach the system, and give a direct path to the key
task. A known failure is saying "nothing here" while data is still
loading.

**Consequence:** every list has an empty state that says why it's empty
and offers the one next step ("Link your first device"). Pages are
rendered on the server, so there's no "loading" state that can be
mistaken for empty.

## Sources

- NN/g: [match between system and real world](https://www.nngroup.com/articles/match-system-real-world/),
  [data tables](https://nngroup.com/articles/data-tables),
  [indicators, validations, notifications](https://nngroup.com/articles/indicators-validations-notifications),
  [visual indicators](https://www.nngroup.com/articles/visual-indicators-differentiators/),
  [error message guidelines](https://www.nngroup.com/articles/error-message-guidelines/),
  [empty states](https://nngroup.com/articles/empty-state-interface-design)
- GOV.UK: [writing for GOV.UK](https://www.gov.uk/guidance/content-design/writing-for-gov-uk),
  [writing for user interfaces](https://gov.uk/service-manual/design/writing-for-user-interfaces),
  [HMRC green button](https://design.tax.service.gov.uk/hmrc-content-guide/green-button)
- Times: [GitLab](https://design.gitlab.com/content/date-and-time),
  [Cloudscape](https://cloudscape.design/patterns/general/timestamps/),
  [PatternFly](https://www.patternfly.org/components/timestamp/design-guidelines),
  [Close](https://making.close.com/posts/ultimate-guide-to-timestamps/),
  [UX Movement](https://uxmovement.com/content/absolute-vs-relative-timestamps-when-to-use-which/)
- Status colour: [KDE HIG](https://develop.kde.org/hig/status_changes/),
  [Dynatrace](https://developer.dynatrace.com/design/patterns/status-and-health/),
  [Carbon](https://carbondesignsystem.com/patterns/status-indicator-pattern)
