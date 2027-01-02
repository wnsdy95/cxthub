# CXTHub component spec, v2.23

This is the contract for every component the reference screens use. cxthub
copies this file and `tokens/tokens.css` at a pinned commit of this
repository and builds its own components from them.

- **Tokens** are named without their value: `--color-ink`, `--space-4`. The
  value lives only in `tokens/tokens.css`. Section 1 says which layer each
  token belongs to and how to choose one for a new element.
- **Line widths** have names here: a *hairline* is `--border-width-hairline`,
  a *strong* line `--border-width-strong`, an *edge* `--border-width-edge`, a
  *bar* `--border-width-bar`.
- **Reference screens** are the Swiss pages in
  `explorations/2026-12-juice/swiss/`. Every component below is drawn there in
  both themes, at 375px and at full width; `COVERAGE.md` says which page shows
  which cxthub screen. Class names are given so you can inspect them; they are
  not part of the contract. cxthub names its own classes.
- **Copy** in examples comes from cxthub's
  `frontend/web/src/i18n/locales/en.ts` where it exists.

Contents

1. [Foundations](#1-foundations)
2. [Public header and footer](#2-public-header-and-footer)
3. [App top bar and repository tabs](#3-app-top-bar-and-repository-tabs)
4. [Menu drawer and side menu](#4-menu-drawer-and-side-menu)
5. [Breadcrumb](#5-breadcrumb)
6. [Buttons](#6-buttons)
7. [Links](#7-links)
8. [Text input, search and text area](#8-text-input-search-and-text-area)
9. [Select menu and menu button](#9-select-menu-and-menu-button)
10. [Theme toggle](#10-theme-toggle)
11. [Navigation tabs](#11-navigation-tabs)
12. [Segmented control](#12-segmented-control)
13. [Segment switcher](#13-segment-switcher)
14. [Badges, tags and chips](#14-badges-tags-and-chips)
15. [Status marks](#15-status-marks)
16. [Author and agent marks](#16-author-and-agent-marks)
17. [Commit card](#17-commit-card)
18. [Segment card](#18-segment-card)
19. [Conversation](#19-conversation)
20. [Disclosure](#20-disclosure)
21. [Notices and banners](#21-notices-and-banners)
22. [Command block and copy button](#22-command-block-and-copy-button)
23. [Movable divider](#23-movable-divider)
24. [Show N more](#24-show-n-more)
25. [Pricing: plan cards and comparison table](#25-pricing-plan-cards-and-comparison-table)
26. [Billing: summary, seat stepper, storage meter](#26-billing-summary-seat-stepper-storage-meter)
27. [Sheet](#27-sheet)
28. [Page states: loading, empty, error, no access](#28-page-states-loading-empty-error-no-access)
29. [Commit graph](#29-commit-graph)
30. [Activity heatmap](#30-activity-heatmap)
31. [Avatar and avatar upload](#31-avatar-and-avatar-upload)
32. [Repository switcher](#32-repository-switcher)
33. [Sign-in card](#33-sign-in-card)
34. [Device approval](#34-device-approval)
35. [MCP consent](#35-mcp-consent)
36. [Analytics consent banner](#36-analytics-consent-banner)
37. [Switch, checkbox and radio cards](#37-switch-checkbox-and-radio-cards)
38. [File input](#38-file-input)
39. [Password field](#39-password-field)
40. [Save bar](#40-save-bar)
41. [Data tables](#41-data-tables)
42. [Markdown](#42-markdown)
43. [Conversation parts](#43-conversation-parts)
44. [Collectors waiting](#44-collectors-waiting)
45. [Upload tokens](#45-upload-tokens)
46. [Notification history](#46-notification-history)
47. [GitHub connections and repository picker](#47-github-connections-and-repository-picker)
48. [Organization, team and enterprise screens](#48-organization-team-and-enterprise-screens)
49. [Invitations and setting-change requests](#49-invitations-and-setting-change-requests)
50. [Drop-down](#50-drop-down)
51. [Not found and app errors](#51-not-found-and-app-errors)
52. [Repository screens: public browse, dashboard, settings, create](#52-repository-screens-public-browse-dashboard-settings-create)
53. [Legal and long documents](#53-legal-and-long-documents)
54. [Toast](#54-toast)
55. [Session lists and search](#55-session-lists-and-search)
56. [Forms: how they are put together](#56-forms-how-they-are-put-together)
57. [Scrollbar](#57-scrollbar)
58. [E-mail](#58-e-mail)
59. [Countdown](#59-countdown)
60. [Maintenance](#60-maintenance)
61. [Left to cxthub on purpose](#61-left-to-cxthub-on-purpose)
62. [Token index](#62-token-index)
63. [Outline of a page](#63-outline-of-a-page)

---

## 1. Foundations

These rules hold for every component. A section below only repeats them where
a component differs.

### Token layers

`tokens/tokens.css` has three layers. `tokens/tokens.json` keeps the same three
and the references between them.

1. **Primitives** (`--ref-*`): the only raw values. Named by scale, so they say
   nothing about where they are used. No page, component or section here names one.
2. **Semantic tokens**: a job ("the ground of the page", "the gap of step 4").
   Each points at a primitive. The two themes differ here and only here.
3. **Component tokens**: a knob one component needs, such as `--button-height`.
   Each points at a semantic token.

The last section, the token index, lists every token with its layer. **To choose a token for a new
element:**

1. Look for a semantic token whose *job* fits. A value that happens to match is not
   a reason; a job that fits is, even when you would have picked another value.
2. If the element needs its own knob, because people will want to change it without
   changing everything else, add a component token that points at a semantic one.
   Do not add one that only repeats a semantic token under another name.
3. Only when no value fits, add a primitive to its scale, with a line in
   `tokens/tokens.css` that says why, and a semantic token that points at it.
   Measure a new color with `scripts/contrast.mjs` in both themes first.

What may be written without a token: `0`, percentages and `fr`, viewport units in a
limit, plain numbers such as `line-height: 1`, and the breakpoints below in a media
query. `scripts/layers.mjs` checks this for every reference page and for this file,
and `scripts/check-push.sh` runs it.

### Breakpoints

A media query cannot read a token, so the widths are written out and are the same
everywhere:

| At and below | What changes |
|---|---|
| 1199px | the side menu becomes a drawer; the public navigation and the plan cards rearrange |
| 960px | two panes become one; side columns go above the content |
| 800px | public pages take one column and the small display size |
| 600px | row actions go under their text; the segment list becomes chips |

`--layout-max-width` is 1440px. The narrowest width that must work is 375px.

*Nothing widens the page.* A grid column that takes what is left is written
`minmax(0, 1fr)`, also when it is the only one: a plain `1fr`, or a grid that names no
column, is as wide as its longest word. A long name wraps (`overflow-wrap: anywhere`), a
menu stays inside the window (section 9), and only a table, code, a row of chips or the
heatmap scrolls sideways, each inside its own box.

### Theme

`tokens/tokens.css` states the contract at its top: `data-theme` on `<html>`
(`light`, `dark`, or absent or `auto` to follow `prefers-color-scheme`). The
attribute wins. Every color token is `light-dark()`, so a component never
needs a dark-theme rule of its own. If you find yourself writing one, a token
is missing: add it here instead.

### Surfaces

| Surface | Ground | Text | Secondary text | Rules and edges |
|---|---|---|---|---|
| Paper, the page | `--color-paper` | `--color-ink` | `--color-ink-soft`, then `--color-ink-muted` | `--color-ink` for edges of controls and cards; `--color-hairline` for rules inside a list |
| Panel, a quiet block | `--color-panel` | `--color-ink` | `--color-ink-soft`, `--color-ink-muted` | as paper |
| Ink fill, the selected row or a filled control | `--color-ink` | `--color-paper` | `--color-on-ink-soft` | `--color-paper` |
| Slab, the dark bar a page opens with | `--color-slab` | `--color-on-slab` | `--color-on-slab-soft`, then `--color-on-slab-muted` | `--color-on-slab-muted` for control edges; `--color-slab-rule` for rules |
| Mark, selection only | `--color-mark` | `--color-on-mark` | none | `--color-on-mark` |
| Mark tint, a highlighted row | `--color-mark-tint` | `--color-ink` | `--color-ink-soft` | `--color-ink` |

Every text and UI pair in this table is measured by `scripts/contrast.mjs`
from `tokens/contrast.json` in both themes. A pair that is not in that file
is not allowed until it is added and passes.

### Type

Arimo (`--font-sans`) for what people read; Roboto Mono (`--font-mono`) for
what Git or a terminal prints: shas, branch names, commands, paths, counts in
a transcript, and uppercase section labels. Two weights only:
`--font-weight-regular` and `--font-weight-bold`. Sentence case everywhere
except the mono section label.

| Role | Size | Line height | Letter spacing | Weight |
|---|---|---|---|---|
| Display line (landing and pricing headline, amount due) | `--font-size-72`; at 800px and below `--font-size-43` | `--line-height-72`; `--line-height-43` | `--letter-spacing-display`; `--letter-spacing-display-small` | regular |
| Section heading, page title, price, sheet title | `--font-size-24`; at 800px and below `--font-size-22` | `--line-height-24`; `--line-height-22` | `--letter-spacing-title` | regular on public pages, bold in the app |
| Commit title in the context pane | `--font-size-20` | `--line-height-20` | `--letter-spacing-title` | bold |
| Small title, plan and band titles | `--font-size-18`; `--font-size-20` | `--line-height-18`; `--line-height-20-tight` | `--letter-spacing-text` | bold |
| Body text, public pages | `--font-size-14`; at 800px and below `--font-size-15` | `--line-height-14-tight`; `--line-height-15` | `--letter-spacing-text` | regular |
| Reading text, the conversation | `--font-size-14` | `--line-height-14-read` | `--letter-spacing-ui` | regular |
| Row text in the app (commit subject, segment name) | `--font-size-14` | `--line-height-14` | `--letter-spacing-ui` | bold for a subject, regular for a name |
| App controls, buttons, side menu, notes | `--font-size-13` | `--line-height-13` | `--letter-spacing-ui` | regular |
| Meta line, badge, segmented control | `--font-size-12` | `--line-height-12` | none | regular |
| Command and transcript (mono) | `--font-size-12` | `--line-height-12-read` | none | regular |
| Mono tag and small mono text | `--font-size-11` | `--line-height-11` | none | regular, bold for a branch |
| Section label (mono, uppercase) | `--font-size-11` | `--line-height-label` | `--letter-spacing-label` | bold |

Reading text never runs wider than `--layout-measure`.

### Hangul and signs

Every device shows the same page, so no character is left to the fonts a device happens to
have:

| What | Typeface |
|---|---|
| Latin letters, digits and punctuation | Arimo; Roboto Mono |
| Hangul and the punctuation that goes with it | Pretendard |
| Arrows: ← → ↗ ↳ ⇆ | Noto Sans Math |
| Keys and marks: the command key, the fork, the triangle and the diamond in a transcript, the check | Noto Sans Symbols 2 |

The last three stand *under* both typefaces. Each is cut to the characters CXTHub needs and
declared under the names 'Arimo' and 'Roboto Mono', in both weights, with a `unicode-range`.
So no rule names them: an element asks for `--font-sans` or `--font-mono`, and each character
finds its typeface. The two tokens name the three as well, at the end of their lists, for a
place where a cut is missing. The reference pages take the signs in the same way
(`swiss.css`).

- A new sign needs its place in a cut first. Without one each device draws it in its own way.
- The signs have one weight: they stay regular in bold text.
- Hangul under `--font-mono` is the same Pretendard, and a syllable is not as wide as two
  mono letters. Never line up columns by counting characters.
- Pretendard's license reserves its name, so a cut of it may not carry the name.

### Language

CXTHub follows the browser's language. Someone whose browser has Korean as its first
language gets Korean; everyone else gets English, whatever their language is. There is no
setting for it and nothing is remembered: a change in the browser shows at the next load.
So no page draws a choice of language. The one link between the two is on the legal pages,
because the Korean version governs there (section 53).

Every page works in both:

- Korean words are longer or shorter than the English ones. No width, row or line break
  depends on the length of an English word.
- Korean text breaks between words, never inside one (`word-break: keep-all`). Only a
  word longer than its line is broken (`overflow-wrap`).
- The page's `lang` names the language it is shown in.

### Dates and limits

A page writes a date in the reader's language and time zone: "Jan 2, 2027", and with the time
"Jan 2, 2027, 4:43 PM". How an e-mail writes it: section 58.

*A limit within a day shows the hour.* Where something can still be done on the last day, the date
alone is wrong. "Before January 20" leaves out the morning of the 20th, which still counts; "until
January 20" also promises its evening, which may not count. So a sentence that says before, until or
by when somebody can restore, answer, accept or upload shows the date and the time.

A day on which something happens by itself keeps the date alone: the next payment, "Deleted on", "Held
since".

### Focus

Focus is always visible and never color alone: a ring of `--focus-width` in
`--color-focus`, drawn with `outline` on `:focus-visible`.

- Outside a control: `outline-offset: var(--focus-offset)`.
- Inside a list row, a chip, or a control filled with ink:
  `outline-offset: var(--focus-offset-inset)`.
- On the slab: `--color-focus-on-slab`.
- On the search field, which is filled with `--color-on-slab`: `--color-mark`, because a
  soft-white ring would vanish against it.
- On the chosen theme, which is filled the same: `--color-slab`, inside it and off its edge.
  In high contrast mode `HighlightText` (section 10).
- On the mark: `--color-on-mark`.
- A focused graph node draws its ring in `--color-focus` (see section 29).

Nothing removes an outline without drawing a ring in its place, except on what only a script
can focus (`tabindex="-1"`):

- a container, such as the opened drawer: focus moves on at once to something inside it;
- a heading or a note the reader is moved to when the page changes in place or because something
  was done ("{name} is deleted. You can restore it here."). It cannot be pressed and
  Tab does not stop there, so a frame around it looks like a fault. The focus is there all
  the same: a screen reader reads it, and the next Tab goes on from it.

### Targets and hover

- Every pointer target is at least `--layout-target-min` square, counting
  its padding. A list row or a chip a finger selects is at least
  `--layout-row-min-height` tall.
- Hover never carries meaning that focus does not also show.
- A finger leaves none of the browser's tint. What it touches takes its hover look.
- Hover on a row or a text link underlines the name at
  `--font-underline-offset`. Hover on a button inverts it (section 6).

### Disabled

Prefer not to disable. Leave the control on and say what is missing when it
is used, or hide an action the person can never take and say why in a hint.
When a control must be disabled:

- set the `disabled` attribute (or `aria-disabled="true"` when it must stay
  focusable to explain itself);
- draw the text and edge in `--color-ink-muted`; on the slab,
  `--color-on-slab-muted`;
- no hover change, `cursor: not-allowed`;
- keep the label: never swap the words for a disabled look alone.

A button's label always stays readable: `--color-ink-muted` holds 4.5:1 on
paper and panel.

### Motion

Motion answers an action; nothing moves on its own, a loading state included.
`--duration-fast` for hover and press, `--duration-base` for a menu or
a disclosure, `--duration-slow` for a drawer or a sheet; `--easing-out` when
something arrives, `--easing-in-out` when it moves within the page. Under
`prefers-reduced-motion: reduce` every duration is zero, so never wait for
`transitionend`. A wait is not motion and stays as it is: `--delay-intent` before
something answers a pointer that may only be passing, `--delay-loading` before a wait is
shown at all (section 28), `--delay-linger` before
something that showed by itself goes away. A script that reads a time from the style sheet
has to expect both units: a production build may write milliseconds as seconds, and a
number read without its unit is then a thousand times too small. On the landing page only, a figure may draw itself once as it
comes into view: `--duration-reveal`, its parts `--duration-stagger` apart.

### Drawings on the public pages

A drawing shows what the product does, with the product's own things: a commit, the
parts of the sessions behind it, the graph. It never shows the app's navigation
(Repositories, Settings, Sign out), which tells a newcomer nothing.

Reference: `landing.html` (`.fig-*`), the drawing over "$ git push". A pushed commit
in the look of a chosen commit row (`--color-ink` ground, `--color-paper` title,
`--color-on-ink-soft` sha and branch), and a line from its dot to two cards with a
hairline ink edge. Each card is a part of a session: the agent's mark and name, who
asked, the question in `--color-ink`, the answer in `--color-ink-soft`. The words are
plain enough to follow without knowing the product, and all names are invented.

- Inline SVG with `role="img"` and one `aria-label` that tells the same story. The
  drawing holds nothing to press.
- Its type is the app's: `--font-size-14` for what was said, `--font-size-12` for the
  rest. The drawing shrinks with its column, so at 1199px and below the same words are
  set in `--font-size-16` and `--font-size-14`, and the column is never narrower than
  half the page: the text goes across, the two drawings stand side by side under it. At
  800px and below everything is one column.
- No public page has a picture file of the app. A search engine cannot read one, it is not sharp
  at every size, it shows one theme and one language, and it is out of date with the next release.
  The drawing and the sample list follow all of them. A guide explains the screens themselves, so
  it draws parts of them as text in HTML (section 53).

The *sample commit list* on the landing page (`.cxg-row`) shows the graph with invented
commits. Its rows lead nowhere, so they are plain text: no link, no focus stop, no
pointer, nothing on hover. The one link is the line under the list.

### Icons and the logo

Icons are inline SVG in `currentColor`, `aria-hidden="true"`, next to a word
that says the same thing. A button with no visible word has visually hidden
text (the `.vh` pattern: absolute, a hairline square, `clip-path: inset(50%)`).

The logo is the traced mark from the reference pages: on paper it is filled
`--color-ink` with the dog cut out, so the dog shows the ground; in the app's
top bar it is filled `currentColor` on the slab. It sits well on the soft
white. cxthub's own `cxt-logo-light-theme.svg` paints a white square behind
the drawing, which shows as a lighter box on `--color-paper`; it needs a
version without that square (the same drawing, not a redraw). The dark-theme
asset is a near-white square and would glare on the dark ground the same way.

---

## 2. Public header and footer

Reference: `landing.html`, `pricing.html` (`.slab`, `.nav-*`, `.band-footer`).

**Anatomy.** Public pages use `--layout-max-width-public`. The page opens with
the slab: the wordmark, four navigation links, Sign in, Sign up (a filled on-slab
button) and the theme toggle, on one row over a hairline `--color-on-slab` rule. The headline follows on the slab.
The footer is three columns over a hairline ink rule: the wordmark and copyright
line, then two link lists. The last list ends its column; the footer is as high as its
content.

The landing page asks for the sign-up twice: in the slab and with the button of step 1.
There is no closing band that asks again. Its prices are the plain prices; the launch
offer is on the pricing page and in the checkout, so the first page waits for no answer
from the server.

*Guide for teams* is a band of two halves: at the left the heading as a link to the guide, at the right the
heading "More guides", one line on what these are ("Each of these answers one question, with examples we
ran ourselves."), and a list of four links to articles. At 800px and below the right half stands
under the left. It is made of the page's own heading, text and list.

**States.**

- Navigation link: default `--color-on-slab`; hover and focus draw a hairline
  underline that grows from the left over `--duration-base`; the current
  page (`aria-current="page"`) is bold with the underline drawn.
- Signed in: the create and account menus (section 9) take the place of Sign in and
  Sign up. The rest of the page is the same.
- Footer link: hover and focus move it `--space-1` right over `--duration-base`;
  current page bold; a link to another site ends in ↗.

**Tokens.** `--color-slab`, `--color-on-slab`, `--color-on-slab-soft`,
`--color-focus-on-slab`, `--color-paper`, `--color-ink`, `--font-size-14`,
`--line-height-14-tight`, `--letter-spacing-text`, `--duration-base`,
`--easing-out`, `--border-width-hairline`, `--space-4`, `--button-height`,
`--button-height-touch`.

**Keyboard and screen reader.** `<header>` holds a `<nav>` with an
`aria-label`; links in reading order. The footer is a `<footer>` with its own
`<nav>` per list. The theme toggle is section 10.

**Breakpoints.** At 1199px and below the navigation links take a full row
under the wordmark and actions. At 800px and below the links sit in two
columns at `--font-size-12`, the footer's columns stack, and every button in the page is
`--button-height-touch` tall (section 6).

---

## 3. App top bar and repository tabs

Reference: `app.html`, `billing.html` (`.top-bar`, `.repo-tabs`).

**Anatomy.** A slab bar, `--layout-top-bar-height` tall, inside
`--layout-max-width`:

1. menu button (three lines and the word Browse) that opens the side menu, where there is one: on
   Sessions;
2. logo and the wordmark CXTHub;
3. breadcrumb: owner / repository, which opens the repository switcher, and a
   visibility badge (sections 5, 14, 32);
4. search field (section 8), on every tab of a repository, between `--layout-width-1` and
   `--layout-width-3` wide;
5. theme toggle (section 10); on a phone, for someone who is signed in, it is in the
   account menu instead (Breakpoints, below);
6. create menu: a + icon button (section 9);
7. account menu: a `--size-mark` `--color-on-slab` square and the person's name.

*Nobody signed in* (a public repository, a public profile): Sign in takes the place of 6
and 7, right after the theme toggle. It is a link in the menu button's look,
`--button-padding-x` at its sides, and stands last, where the account menu is for
everyone else. The search field may use the room. The badge says "Public".
Reference: `app.html`, "Not signed in" under Show this page.

*The search field* belongs to the repository and not to its Sessions. It has the same place on
every tab, on Code repositories, Members and Settings too (`repository.html`). Enter opens Sessions
with the results; where the page has changes that are not saved, it asks first (section 40). Enter
in the empty field leaves the results, and on another tab it does nothing. A repository with nothing
uploaded has no field, because there is nothing to find, and neither has a page outside a
repository. As long as the page does not know yet whether something is uploaded, the field is
there: on a small screen it has a row of its own, and a row that comes later moves the page
(section 28). Where it then turns out that nothing is uploaded, the field goes away again. That is
accepted, because it ends with the first upload.

Under it, on the same slab over a `--color-slab-rule` line, the repository
tabs (section 11).

**States.** Icon buttons and the menu button: default a hairline inset edge in
`--color-on-slab-muted`; hover and open invert to `--color-on-slab` ground
with `--color-slab` text; the menu button's edge turns `--color-on-slab`
while the menu is open (`aria-expanded="true"`). Focus as on the slab.

**Tokens.** `--color-slab`, `--color-on-slab`, `--color-on-slab-soft`,
`--color-on-slab-muted`, `--color-slab-rule`, `--color-focus-on-slab`,
`--color-mark`, `--layout-top-bar-height`, `--layout-max-width`, `--size-control`,
`--button-padding-x`, `--font-size-13`, `--line-height-13`, `--font-size-11`, `--font-mono`.

**Keyboard and screen reader.** `<header>` with the menu button first.
The menu button has `aria-expanded` and `aria-controls` pointing at the side
menu. The search field sits in `role="search"`. The account menu's summary
reads the name, then visually hidden ", Profile menu". Tab goes through the bar in
the order it is drawn: with nobody signed in, the theme, then Sign in.

**Breakpoints.** When the bar is short of room, the search field gives way first, down
to `--layout-width-1`; only then are the owner and the repository name cut with an
ellipsis. At 1199px and below the menu button opens a drawer (section 4). Sign in keeps
its words at every width. At 960px and below the words Browse, CXTHub and
the owner before a repository's name are visually hidden (still read) and the account menu
shrinks to its square in a `--button-height` box. On a profile the owner is the name itself and
stays. The hidden owner is a link, so it shows while it has the focus: in the place
of the name, on `--color-slab`, and nothing moves. No link or button may take the focus and stay
hidden. The word CXTHub is hidden on every page of the app, with or
without a name in the bar, so the bar is the same everywhere; public pages and entry
cards keep it. At 600px and below the visibility badge is visually hidden (still read),
so the name fits.

*Where the theme toggle stands* on a small screen. Reference: `repository.html`, "The bar
on a phone".

**Signed in, at 600px and below, it is not in the bar.** It is the last row of the account
menu, under a hairline, with its words (sections 9 and 10), so it takes no row of a small
screen. In every other case it is in the bar, and a name in the bar decides where:

| The bar holds | First row | Second row |
|---|---|---|
| a name and a search field (every tab of a repository) | menu button on Sessions, logo, name, the two menus (or Sign in) | the search field, then the theme at its right end |
| a name, no search field (a profile, an account page, a repository with nothing uploaded) | logo, name, the two menus (or Sign in) | at 600px and below the theme alone, at the right; above that it is in the first row |
| no name | logo, the theme, the two menus | none |
| a public page or an entry card | logo and the word CXTHub, the theme | none |

Signed in on a phone, the theme leaves its place in this table and nothing takes it: the
search field has the second row to itself, and a row that held only the theme is gone.
Which pages have a name in the bar is cxthub's choice; the rule then follows.

---

## 4. Menu drawer and side menu

Reference: `app.html` (`.menu`, `.side-*`, `.scrim`, `.menu-close`).

**Anatomy.** The side menu is a column `--layout-menu-width` wide with a
hairline ink edge on its right. It holds sections, in this order:

- the views, without a label: All sessions, On Hold with the words "only you", Waiting, each with
  its count (`.ds-count`) at the right end. Their screens are in section 55. When commits that are not
  pushed open to the team is said on the On Hold page, not here;
- *three groups*: Worktrees, Branches (each with its lane swatch), Pull requests (number, title,
  state). Each has a mono label and a list, and folds;
- Archived sessions and Repository details (section 52), without a label;
- the setup address with a copy button (section 22), a fourth group.

An item (`.app-side-item`) is one link, at least `--size-control` high, `--space-1` by `--space-2`
inside and `--space-2` wider at each side than the words above it, so that its words stand in line with them.

**A group folds.** It is a native `<details>` (section 20), and its `<summary>` holds the group's
`<h2>`, the mono label.

- *The label's row* is as wide and as high as an item (`--size-control`), so it is as easy to hit. Its
  margins take the extra height back: with the group open the list looks as it did with a plain label,
  and only the triangle is new.
- *The triangle* stands in the column of the lane swatches, and the label over the names. So
  `--space-2` follows it here, not the `--space-1` of section 20.
- *Open* it has no number, because the list shows what is there.
- *Closed* the number of its items stands at the right end, like the count of an item, or nothing
  while that is not known. The setup address has no number.

**States.**

- Item: default; hover underlines the title; focus ring inset.
- Chosen item (the open page, or a branch or pull request that marks rows in the graph):
  `--color-mark` ground, `--color-on-mark` text, bold title, and an edge-wide bar in `--color-ink`
  on its left. The bar is an edge (`border-left`, with that much less padding), not a shadow. In
  light it is what tells the item, because the ground alone is too close to the page. In dark the
  ground stands out by itself, and the bar has the same color as that of a closed group. High
  contrast mode draws an edge and no shadow, so there the item has the bar and its bold text.
- Group: open by default. Hover underlines the label; focus ring inset. What the person closed stays
  closed in that browser, for every repository.
- *The page comes to an item of a closed group*, by a link, a search or the graph: the group opens.
  That is not remembered, and it does not close by itself when the page goes on, because the items
  under it would move away from the pointer.
- *Closed over the chosen item*: the row of the label has the same bar at its left end, and after the
  number the hidden words "holds the open page". It has no yellow ground: the label is not the item.
- Empty section: say in one line what would appear there and how it gets
  there; never leave a heading over nothing.
- No access: the menu keeps only the setup address.

At 1199px and below the side menu is a drawer:

- closed at first, opened by the menu button;
- fixed to the left, `--layout-drawer-width` wide, at `--z-drawer`, over a
  `--color-scrim` scrim one layer below;
- slides in from the left over `--duration-slow` with `--easing-out`; at
  once under reduced motion;
- a Close button (hairline ink edge) at its top right.

**Tokens.** `--color-paper`, `--color-ink`, `--color-ink-soft`,
`--color-mark`, `--color-on-mark`, `--color-scrim`, `--layout-menu-width`,
`--layout-drawer-width`, `--z-drawer`, `--duration-slow`, `--easing-out`,
`--font-size-13`, `--line-height-13`, `--font-size-11`, `--line-height-label`,
`--letter-spacing-label`, `--border-width-hairline`, `--border-width-edge`, `--size-control`,
`--size-mark`, `--space-1`, `--space-2`.

**Keyboard and screen reader.**

- `<nav aria-label="...">` with one `<section>` per group; its `<h2>` is in the `<summary>`, so a
  screen reader finds it among the headings and hears whether it is open.
- Items are links, or labels of radios when choosing marks the graph. The chosen one has
  `aria-current="page"`.
- The number of a closed group is read with its noun: "4 items".
- Opening the drawer moves focus into it. Escape, the Close button or a click
  on the scrim closes it and returns focus to the menu button. The button's
  `aria-expanded` follows.
- Above 1199px the menu stays open or closed as the person last left it
  (cxthub decides where that is remembered).
- Without script the menu renders below the work area, open.

**Breakpoints.** Above 1199px: a column beside the work area. 1199px and
below: the drawer.

---

## 5. Breadcrumb

Reference: `app.html` (`.repo-crumb`).

**Anatomy.** Owner, a slash, repository name (bold), visibility badge
(section 14). On the slab. In a repository the name is the trigger of the
repository switcher (section 32).

**States.** Each part is a link; hover underlines; the repository name is
a button with a chevron where the switcher is offered, and plain text with
`aria-current="page"` where it is not (a visitor who is not signed in).

**Tokens.** `--color-on-slab`, `--color-on-slab-soft`, `--font-size-14`,
`--line-height-14`, `--font-weight-bold`.

**Keyboard and screen reader.** `<nav aria-label="Breadcrumb">` with an
ordered list; the current part has `aria-current="page"`. The slash is
`aria-hidden`.

**Breakpoints.** At 960px and below the owner and slash are visually hidden;
the repository name stays. At 600px and below the visibility badge is visually
hidden too.

---

## 6. Buttons

Reference: `app.html` (`.btn-*`), `pricing.html` and `billing.html`
(`.btn-white`, `.btn-line`, `.quiet`).

Square corners (`--radius-none`), no shadow. A button's words say exactly
what happens ("Fork from this commit", "Change seats at PayPal"). One primary
button per view or region.

| Kind | Use | Default | Hover |
|---|---|---|---|
| Primary | the one action of a view or region | `--color-ink` ground, `--color-paper` text, hairline ink edge | inverts: paper ground, ink text |
| Secondary | the other actions | `--color-paper` ground, `--color-ink` text, hairline ink edge | inverts: ink ground, paper text |
| On slab | the action on the slab (Sign up) | `--color-on-slab` ground, `--color-slab` text | inverts, with a hairline `--color-on-slab` edge |
| Line | a full-width choice in a list (Start for free, plan choice) | paper ground, hairline ink edge, text left | inverts |
| Quiet | a way out next to a primary (Keep 6 seats) | text only, underlined | underline grows to a strong line |
| Icon | an action shown by an icon alone (+) | a `--button-height` square, hairline edge | inverts |

| Size | Height | Padding at the sides | Type |
|---|---|---|---|
| small, in a row or a note | `--button-height-small` | `--button-padding-x-small` | `--font-size-12` |
| default | `--button-height` | `--button-padding-x` | `--font-size-13` |
| large: page states, public pages, entry cards, sheets, the consent band | `--button-height-large`; at 800px and below `--button-height-touch` | `--button-padding-x-large` | `--font-size-14` |

All keep `--layout-target-min`. At 800px and below every button of a public page is
`--button-height-touch` tall, whatever its kind, Sign up in the slab too. The theme
toggle, a select and links keep their size.

**A destructive action** (Cancel subscription) is a line or secondary button
whose words name what is lost; it is not red. Its sheet says what stays
(section 27).

**States.**

- hover: as in the table, over `--duration-fast`;
- focus-visible: ring outside, `--focus-offset`;
- active (pressed): same as hover;
- selected (a button that stays on, like Set as compare base when set): ink
  fill, as a chosen segment (section 12);
- disabled: section 1;
- loading: keep the width, replace the words with the action in progress
  ("Saving&hellip;"), set `aria-busy="true"`, ignore further presses; no
  spinner.

**Tokens.** `--color-ink`, `--color-paper`, `--color-slab`, `--color-on-slab`,
`--color-focus`, `--color-focus-on-slab`, `--border-width-hairline`,
`--radius-none`, `--font-size-12`, `--font-size-13`, `--font-size-14`,
`--line-height-13`, `--line-height-14-tight`, `--duration-fast`,
`--layout-target-min`, and the size table above.

**Keyboard and screen reader.** `<button type="button">` for actions,
`<a>` for navigation even when it looks like a button. A radio or checkbox
drawn as a button is a `<label>` around a visually hidden input; the focus
ring goes on the label.

**Breakpoints.** At 600px and below a page's primary action may take the full
width. At 800px and below a large button grows to `--button-height-touch`, because a
finger presses it; the small and the default size stay as they are, so rows in the app
keep their height.

---

## 7. Links

**Anatomy and states.**

- **Inline link** in text: `--color-ink`, underlined at
  `--font-underline-offset`; hover thickens the underline to a strong line. Never colored.
- **Navigation link**: sections 2 and 11.
- **Back link** (phones, the context pane): ← Back to commits, a full-width
  row `--layout-row-min-height` tall with a hairline ink rule under it.
- **Link to another site**: ends in ↗ and opens in the same tab unless the
  person asked otherwise.
- **Visited**: no separate style.

**Tokens.** `--color-ink`, `--color-focus`, `--font-size-14`,
`--layout-row-min-height`, `--border-width-hairline`.

**Keyboard and screen reader.** The accessible name contains the visible
words (WCAG 2.5.3). A link that only shows a short id (a session id) adds
visually hidden words before it ("Session").

**Breakpoints.** The back link appears only at 960px and below (section 23).

---

## 8. Text input, search and text area

Reference: `app.html` (`.search-input`, `.note-form textarea`).

**Anatomy.** A visible `<label>` above, the field, then a hint in
`--color-ink-soft` under it.

- Field on paper: hairline `--color-ink` edge, `--color-paper` ground,
  `--color-ink` text, `--font-size-14`/`--line-height-14`,
  `--field-padding-x` at the sides, at least `--field-height` tall, square
  corners. A text area grows downward (`resize: vertical`).
- Search on the slab: filled `--color-on-slab`, `--color-slab` text,
  `--font-size-13`, `--size-control` tall, placeholder in `--color-slab-rule`.
- The browser adds nothing of its own. A *number* has no arrows in its field: it is typed,
  and the up and down keys still change it. A *search* has no cross: it is left by emptying
  the field and pressing Enter.
- Where the pointer is a finger (`pointer: coarse`), the text of every field is
  `--font-size-16`/`--line-height-16`: a phone zooms the page into a field with smaller text.

**States.**

- placeholder: an example of the input, never the label;
- hover: no change;
- focus-visible: ring outside at `--focus-offset` (on the slab, the search
  field's ring is `--color-mark`, touching the field);
- error: the edge stays ink and gains a strong `--status-bad-edge` line inside
  its bottom; a line under the field in `--status-bad-text` says what is wrong
  and how to fix it, linked with `aria-describedby`; `aria-invalid="true"`;
- read only: no edge, `--color-panel` ground, the text can be selected;
- disabled: as read only, with `--color-ink-muted` text.

**Tokens.** `--color-ink`, `--color-paper`, `--color-panel`,
`--color-ink-soft`, `--color-on-slab`, `--color-slab`, `--color-slab-rule`,
`--color-focus`, `--color-mark`, `--status-bad-text`,
`--border-width-hairline`, `--radius-none`, `--font-size-13`,
`--font-size-14`, `--line-height-14`, `--font-size-16`, `--line-height-16`.

**Keyboard and screen reader.** Native input behaviour. The hint and any
error are tied to the field with `aria-describedby`. Notes say "Known secret
formats are masked before the note is stored." before saving.

**Breakpoints.** Fields take the width of their column, up to
`--layout-width-4` for a form. At 960px and below the top bar's search is in the second row (section 3).

---

## 9. Select menu and menu button

### Select menu

Reference: `repository.html`, `account.html` (`.sel`).

It is the native element, styled as the text input, so the keyboard and
screen-reader behaviour is the platform's:

- hairline `--color-ink` edge, `--color-paper` ground, `--color-ink` text,
  `--field-height` tall, `--field-padding-x` at the sides, room on the right
  for a chevron;
- in a row of a list or a toolbar: `--button-height` tall and as wide as its
  longest choice (the drop-down, section 50);
- `appearance: none`; the chevron is an inline SVG beside it, `--size-icon-small`,
  that does not take the pointer;
- states as the text input; the open list is the platform's own.

A month is chosen here too (the month of the storage usage), not in the browser's own field
for a date, which looks different in every browser.

**Tokens.** As the text input.

**Keyboard and screen reader.** Native: Space or Alt+Down opens, arrows move,
typing jumps, Enter chooses, Escape closes. A visible `<label>`, or in a row
an `aria-label` that names the row ("Change mina's organization role").

**Breakpoints.** In a form it takes the field's width at every size.

### Menu button

Reference: `app.html` and `billing.html` (`details.dd`): the create menu (+)
and the account menu. `account.html` and `deletions.html` have the account menu.

**Anatomy.** A button (the `<summary>`) and a list of links under it:
`--color-paper` ground, hairline ink edge, at least `--menu-min-width` wide,
`--space-2` below the button, at `--z-menu`. It ends where the button ends, at the right.
Where it would then pass the left side of the window, it begins where the button begins.
It is never wider than the window less `--space-6`. Items are `--space-2` by `--space-4`,
`--font-size-13`. The create menu holds New repository, New organization and
New enterprise. The account menu opens with @username, then Profile,
Organizations, Enterprises, GitHub connections, Billing, Account settings, Deleted and,
after a rule, Sign out. The list beside the account pages has the same pages in the same order
(section 48). At 600px and below the theme toggle is its last row, under a hairline
`--color-hairline` rule, `--space-3` by `--space-4` around it (section 10). Both
are drawn open on `repository.html`.

*A menu that chooses for what* (`.menu-wide`, `pricing.html`) stands under a button that is as wide as
its column, such as "Choose Pro" on a plan card (section 25).

- The button has a chevron at its right end, so it says that it opens something and does not act yet.
- The menu is exactly as wide as the button and begins and ends with it. It lies over what is below.
- It is at most eight items high. Then the list scrolls inside, and what stands under the list stays in
  sight.
- An item has the name at the left, which may break, and at the right, in at most half the width, a few
  words on how it stands, at `--font-size-11`.
- *An item that cannot be chosen* stays in its place in the list, in `--color-ink-muted`, and its words
  say why. It is text, not a link that is switched off: no focus stop, nothing on hover.
- Links that lead elsewhere stand under the list, below a hairline `--color-hairline` rule.

**States.** Item hover: ink fill, paper text. Item focus: the ring, inside. Button open: as hover
(section 3). A list without an item says so in one line, and the links under it lead on.

*The page that is open* is bold in the account menu and has `aria-current="page"`. On hover it
turns over like the others. A page that lies under one of them marks its parent:
"/settings/organizations/new" marks My organizations. A repository lies under a person's name but
is no page of this list, so it does not mark My profile. Where no page of the list is open,
nothing is marked.

**Tokens.** `--color-paper`, `--color-ink`, `--color-focus`, `--z-menu`,
`--border-width-hairline`, `--font-size-13`, `--line-height-13`, `--font-weight-bold`,
`--focus-offset-inset`.

**Keyboard and screen reader.** A disclosure, not an ARIA menu: Enter or
Space on the button opens and closes it; Tab moves through the links; Escape
closes it and returns focus to the button. The items are plain links, read
as a list. When a page is chosen and the bar stays, the list closes and the focus goes to the
button too, because the chosen link is gone. The button says what it opens ("Create new",
visually hidden next to the +). The theme in the account menu is a radio group: Tab reaches the chosen one and
the arrow keys belong to it.

**Breakpoints.** The list stays inside the window at 375px, also under the bar of a public
page, where its button stands at the left. The theme is in the account menu at 600px and
below only.

---

## 10. Theme toggle

Reference: every page (`fieldset.theme`); in a menu, `app.html`, `billing.html`,
`account.html` and `deletions.html` at 600px and below.

**Anatomy.** A fieldset with the legend "Theme" (visually hidden) and three radios drawn
as one control, an icon each: a half-filled circle for Auto, a sun for Light, a moon for
Dark. Each is `--size-control` wide and `--layout-target-min` tall; at 960px and below as
tall as the other controls of the bar, `--size-control` with the edge. The icon is
`--size-icon` with a hairline stroke. Its word is visually hidden, so a screen reader has
it, and it is the tooltip. On the slab: a hairline `--color-on-slab-soft` edge; the chosen
one is filled `--color-on-slab`, its icon `--color-slab`.

*Inside a menu*, where there is room, each choice shows its icon and its word,
`--space-2` apart, `--size-control` tall with `--space-3` at its sides, at
`--font-size-13`. On paper the edge is ink, and the chosen one is filled with ink, its
icon and word `--color-paper`.

**States.** Default Auto. Focus ring `--color-slab`, because the chosen one is filled with
`--color-on-slab`. It stands inside, `--focus-width` off the edge, so that a line of the fill
is left around it: at the edge the ring would run into the slab and the choice would only
look smaller. In a menu the ring is `--color-ink`, outside. Choosing writes `data-theme` on
`<html>` (or removes it for Auto) at once; the page does not reload or animate.

*High contrast mode* (`forced-colors`) draws every ground alike, so there the chosen one
takes the system's own pair for what is chosen, `Highlight` and `HighlightText`
(`forced-color-adjust: none`). Its ring is `HighlightText` too: of the system's colors only
that one is sure to show on `Highlight`.

**Tokens.** `--color-on-slab`, `--color-on-slab-soft`, `--color-slab`,
`--color-ink`, `--color-paper`, `--size-control`, `--size-icon`,
`--layout-target-min`, `--border-width-hairline`, `--space-2`, `--space-3`,
`--font-size-13`, `--line-height-13`, `--focus-offset`, `--focus-offset-inset`.

**Keyboard and screen reader.** A radio group: Tab reaches the chosen radio,
arrows move and choose. Read as "Theme, Auto, radio button, 1 of 3".

**Breakpoints.** At 960px and below it is as tall as the bar's other controls. At 600px and
below, signed in, it is in the account menu and not in the bar; signed out it stays in the
bar (section 3).

---

## 11. Navigation tabs

Reference: `app.html` (`.repo-tabs`): Sessions, Code repositories 1,
Members 4, Settings.

**Anatomy.** Links in a row on the slab under a `--color-slab-rule` line,
`--space-6` apart, each with an optional mono count. These are pages, not ARIA tabs.

**States.**

- default `--color-on-slab-muted`;
- hover `--color-on-slab`;
- current page (`aria-current="page"`) `--color-on-slab`, bold, with a strong
  `--color-on-slab` line along its bottom;
- focus ring `--color-focus-on-slab`.

**Tokens.** `--color-on-slab`, `--color-on-slab-muted`, `--color-slab-rule`,
`--color-focus-on-slab`, `--font-size-13`, `--line-height-13`,
`--letter-spacing-ui`, `--font-size-11`, `--font-mono`,
`--border-width-strong`.

**Keyboard and screen reader.** `<nav aria-label="Repository">` with links;
Tab moves between them. Counts are part of the link's name.

**Breakpoints.** The row scrolls sideways without a scrollbar when it does
not fit; the current tab is scrolled into view. At 960px and below the gap
is `--space-5`.

**On paper** (the tabs of a profile, an organization or an enterprise;
`organization.html`, `.page-tabs`): the same links over a hairline ink rule,
`--space-5` apart, `--color-ink-soft`; hover ink and underlined; the current
one ink, bold, with a bar along its bottom. The row wraps; it does not scroll.

---

## 12. Segmented control

Reference: `app.html` (`.seg-group`) and `session.html` (`.seg`): Conversation only,
Prompts only, Everything; `pricing.html` and `billing.html` (`.seg`: monthly or yearly
prices, the page-state switch).

**Anatomy.** A fieldset with a hairline ink edge holding two to five radios
drawn as joined buttons with hairline ink rules between them. A legend names the choice
(visually hidden when a heading beside it already does). In the app each button is at
least `--size-control-small` tall.

Use it, not a select, when there are two to five short choices that fit in one row at
375px: every choice is in view and one press away. A select is for longer lists and for
values in a form (sections 9 and 50).

**States.** Default paper ground, ink text. Chosen: ink fill, paper text,
bold. Hover: underline. Focus: ring outside, `--focus-offset`. The control
changes what the region shows at once; it never submits.

**Tokens.** `--color-ink`, `--color-paper`, `--color-focus`,
`--border-width-hairline`, `--font-size-12`, `--line-height-12`,
`--letter-spacing-ui`, `--size-control-small`, `--space-1`, `--space-2`, `--space-3`.

**Keyboard and screen reader.** A radio group (as section 10).

**Breakpoints.** At 960px and below the app's control drops to `--space-2` of
padding a side. If it no longer fits, it wraps under its heading.

---

## 13. Segment switcher

Reference: `app.html` (`.segsw-*` in `swiss.css`), drawing rules in
`graph.html` (Segment switcher).

**Anatomy.** Under the heading "Segments at this commit (N)", one row per
segment:

- agent mark and agent name (section 16), mono;
- segment name (the title of the session's part);
- where it ran ("alex's computer 2");
- meta: "Segment 2 of 3", command count, time range.

When a commit has one segment the row is shown without the list (`.segsw-solo`:
no edge, no selection). Under the list, the chosen segment's card (section
18), then its conversation (section 19).

**States.**

- default: rows separated by `--color-hairline`, at least
  `--layout-row-min-height` tall;
- hover: the name underlines; the commits this segment covers are tinted
  `--color-mark-tint` in the graph;
- focus-visible: ring inset; the same commits are tinted;
- selected (`aria-selected="true"`): an ink bar on its left
  (`--shadow-selected`) and a bold name;
- no content (a segment with no conversation to show): the row stays, never
  hidden; its meta ends in a dashed badge, "no conversation", and the panel
  says why;
- more than four: the first four show, then "Show N more" (section 24);
- loading, error: section 28, inside the pane.

**Tokens.** `--color-ink`, `--color-ink-soft`, `--color-hairline`,
`--color-mark-tint`, `--color-focus`, `--color-paper`, `--shadow-selected`,
`--border-width-bar`, `--layout-row-min-height`, `--font-mono`,
`--font-size-11`, `--font-size-12`, `--font-size-14`, `--line-height-14`,
`--letter-spacing-ui`, `--letter-spacing-label`.

**Keyboard and screen reader.**

- `role="tablist"` with `aria-orientation="vertical"`, labelled by the
  heading; each row is `role="tab"` with `aria-selected` and `aria-controls`
  pointing at the panel (`role="tabpanel"`).
- One row is in the tab order (roving `tabindex`).
- Up and Down (and Left and Right) move focus, wrapping; Home and End go to
  the first and last.
- Enter or Space chooses: activation is manual, because choosing loads the
  conversation.
- Each row reads as one sentence: hidden commas join the parts ("Claude Code,
  Make retries safe to repeat, alex's computer 2, Segment 2 of 3, 41
  commands, ...").
- The chosen segment is part of the address, so Back returns to it.

**Breakpoints.** At 600px and below the list becomes a row of chips that
scrolls sideways (`scroll-snap-type: x proximity`):

- each chip shows the agent mark, the name (cut with an ellipsis at
  `--layout-name-max-width`)
  and "Segment N of M";
- hairline ink edge; the chosen chip is an ink fill with paper text, and its
  focus ring moves outside;
- every chip is shown, so there is no "Show N more";
- the keyboard pattern stays the same.

---

## 14. Badges, tags and chips

Reference: `swiss.css` (`.b`, `.cg-branch`, `.cg-rel`), `app.html` (`.tag`,
`.graph-filter-pill`, `.repo-visibility`, `.n`).

| Kind | Look | Use |
|---|---|---|
| Badge | hairline ink edge, paper ground, `--font-size-12`, `--badge-padding-y` by `--badge-padding-x` | a short state in words: merged, open |
| Status badge | status text, bg and edge (section 15) | "not on the remote", "only you", "PayPal refused the payment" |
| Pending badge | a status badge with a dashed edge (`--border-style-pending`) | not on the remote yet |
| Mark badge | `--color-mark` ground, `--color-on-mark` text and edge, bold | the chosen thing: "base" in a compare |
| Tag | hairline ink edge, mono `--font-size-11`, `--graph-label-padding-y` by `--graph-label-padding-x` | a fact about a row: "same segment" |
| Branch label | a tag with a `--graph-label-swatch-size` lane swatch before the name, `--graph-label-gap` apart, bold | a branch name in a row |
| Branch head label | the branch label as an ink fill (`-on-ink` lane colors) | the newest commit of a branch |
| Left branch label | the branch label in a gray edge with a hollow swatch, regular, in `--color-ink-soft` | a branch name that still stands at commits from before a rebase; it is no lane's name any more |
| Relation label | a tag, with a small drawing in front that has the shape of the commit in the graph; a dotted edge (`--graph-label-link-border-style`) and no drawing for a cherry-pick, whose line is dotted | "Squash-merged #42 &middot; 2 commits", "#46 open", "#41 closed, not merged", "Cherry-picked as b8801de, 5c92e07"; several commits wrap (section 29) |
| Count | mono `--font-size-11`, regular, after a word | Members 4, Segments at this commit (3) |
| Visibility badge | mono, uppercase, hairline `--color-on-slab-muted` edge on the slab | public, private |
| Filter chip | `--color-mark` ground, mono, the marked thing's name, then a Clear control in a hairline `--color-on-mark` edge | a branch or pull request marking the graph |

**States.** Badges, tags and counts are static. A filter chip's Clear
control inverts on hover and takes a `--color-on-mark` focus ring. A chip that
selects is the segment switcher's phone form (section 13).

**Tokens.** `--color-ink`, `--color-paper`, `--color-mark`,
`--color-on-mark`, `--color-on-slab-muted`, `--color-on-slab-soft`,
`--status-*`, `--lane-*`, `--lane-*-on-ink`, `--graph-label-*`,
`--border-style-pending`, `--border-style-link`, `--font-mono`,
`--font-size-11`, `--font-size-12`.

**Keyboard and screen reader.** Badges and tags are text, read in order.
A shape or color alone never carries the meaning: the words do. The
drawing in a relation label is `aria-hidden`. The filter
chip says what is marked ("Pull request #7") and Clear removes the mark; in
the reference it is the "none" radio of the marking group.

**Breakpoints.** None. A badge with a name in it, such as a branch or a repository, wraps when
the name is long (`white-space: normal`, `overflow-wrap: anywhere`) and is at most as wide as
its row. Fixed words, such as "not on the remote", stay on one line.

---

## 15. Status marks

**Anatomy.** Four levels, each a text color, a background and an edge:
`--status-info-*`, `--status-ok-*`, `--status-warn-*`, `--status-bad-*`
(`-text`, `-bg`, `-edge`). They appear as a status badge (section 14), a
notice (section 21) or the error line of a field (section 8).

**Rules.**

- Always with a word: "Error", "Paid", "Short of seats", "not on the
  remote". Never a dot or a color alone.
- Status text sits on its own background or on paper, never on the slab or
  the ink fill.
- The mark yellow is selection, not a warning. A warning uses
  `--status-warn-*`.
- Use the fewest levels that say it; most rows have no status at all.

**Tokens.** `--status-info-text`, `--status-info-bg`, `--status-info-edge`,
and the same for ok, warn and bad.

**Keyboard and screen reader.** A status that appears after an action is in
a `role="status"` region (polite); a failure that stops the person is
`role="alert"`.

---

## 16. Author and agent marks

**Anatomy.**

- **Agent mark**: a `--size-mark-small` square in `--agent-claude` or
  `--agent-codex`, `--space-2` before the agent's name in mono ("Claude Code", "Codex"). The name is
  always written; the square only helps the eye.
- **Author**: the person's name as plain text ("alex"); in the top bar's
  account menu, a small avatar (section 31) before the name.
- **Where it ran**: "alex's computer 2", in `--color-ink-soft`.

**States.** None. On an ink fill the agent squares keep their color (they
hold 3:1 on ink); on a mark-tint row they add a hairline ink ring.

**Tokens.** `--agent-claude`, `--agent-codex`, `--color-ink`,
`--color-ink-soft`, `--color-on-slab`, `--font-mono`, `--font-size-11`.

**Keyboard and screen reader.** The square is decorative (a `::before`); the
name is read.

---

## 17. Commit card

Reference: `app.html` (`.commit-row`), `landing.html` (`.cxg-row`), drawing
rules in `graph.html`.

**Anatomy.** One row of the commit list, with the graph rail on its left
(section 29):

1. subject (bold) and short sha (mono, right). A commit that was merged as another one has a
   regular subject, and so has a commit from before a rebase, which is `--color-ink-muted` too;
2. tags: branch labels, relation labels, status badges, and for merged work
   "Squash-merged #40 &middot; 2 commits" or "Rebase-merged #40 &middot; 2
   commits". The end of a pull request says "#46 open" or "#41 closed, not merged";
3. meta: who made it, time, "on retry-queue". Where the author that Git names would only be the name of
   a tool, as in a cloud session, the row says the session that made the commit: hidden, the word
   "Session", then its title; "Session 5b0e1d7a" where it has none of its own or the title is the
   subject of the commit again; "2 sessions" where several did. While the sessions are still read
   the name has its place (section 28) and the tool's name does not show first. A commit that was merged as another one says "part of
   #42" instead of the branch;
4. sessions: segment count and agent marks ("3 segments", "Claude Code on a
   computer", "Codex"), on the meta's line, at its right end. They never take a second line:
   what finds no room is cut with an ellipsis, and the open commit shows all of it. At 600px
   and below they have a line of their own, also while they are still read. So a row keeps its
   height when the sessions come after the commits (section 28);
5. under a commit from before a rebase, "Rebased as 71be5df729", or "Newer version: b7d90473f5"
   after a force-push: a small arrow up and a link, with no box. It belongs to the row: the
   ground, the frame of the focus and the lines go around both.

A one-line row is `--graph-row-height`; a two-line row
`--graph-row-height-two-line`; the line that names the newer version
adds `--graph-relation-line-height`, and the box of a cherry-pick takes a little more. Rows are
separated by `--color-hairline`.

**What a rebase left** stands in a fold in the same list item, below the link of the commit
(section 29). There is no rule between the commit and its fold.

**The head of the list** counts both: "Commits 210 &middot; 190 before a rebase". What
force-pushes left is counted apart, "1 before a force-push", and each part is there only when
there is one. The first number is the rows a reader sees with every fold closed.

Commits not pushed yet sit in their own band at the top, headed "Committed,
not pushed yet" with an "only you" badge.

**States.**

- hover: the subject underlines;
- focus-visible: ring inset; the node's ring turns `--color-focus`;
- selected (the commit shown in the context pane): ink fill, paper text,
  `--color-on-ink-soft` meta, lanes switch to their `-on-ink` colors, tags
  invert, and the node has a ring in `--color-paper`. All of it belongs to the commit's own row.
  The fold in the same list item stays as it is;
- highlighted (marked by a branch, a pull request or the hovered segment):
  `--color-mark-tint` ground, an edge-wide ink bar on the left, and a
  `--graph-highlight-ring-width` ink ring on the node;
- compare base: a mark badge "base";
- pending (not pushed): dashed node, the badge "not on the remote";
- high contrast mode (`forced-colors`) draws every ground alike: the selected row has a frame
  and its node a ring, both `Highlight`;
- empty list: section 28.

**Tokens.** `--color-ink`, `--color-paper`, `--color-on-ink-soft`,
`--color-ink-soft`, `--color-hairline`, `--color-mark-tint`,
`--color-focus`, `--lane-*`, `--lane-*-on-ink`, `--graph-row-height`,
`--graph-row-height-two-line`, `--graph-node-*`, `--border-width-edge`,
`--font-size-14`, `--line-height-14`, `--font-size-12`, `--font-size-11`,
`--font-mono`.

**Keyboard and screen reader.**

- Each row is one link to the commit; Tab moves row to row.
- It reads as one sentence: hidden commas join subject, sha, tags, meta and
  sessions. The rail is `aria-hidden`; everything it shows is also in words.
- The selected row has `aria-current="true"`.

**Breakpoints.** At 960px and below the list takes the full width, a row
opens the commit in place of the list (section 23), and the rail's
padding tightens by `--space-1`.

---

## 18. Segment card

Reference: `app.html` (`.segd`, `.summary-block`).

**Anatomy.** Under the segment switcher, the chosen segment's facts, each a
mono label and a value:

- SESSION: the session id (a link), when it started, record and command
  counts, sub-sessions;
- WHY IT ENDS HERE: "linked by the printed commit number";
- SUB-SESSIONS SPAWNED IN THIS SEGMENT: links, each named as in section 55, with its
  record count;
- SUMMARY AT THIS COMMIT: a disclosure (section 20);
- for a copied segment: "copy of 5b0e1d7a93" in the meta.

Commit actions sit above it in the context pane's header: the commit title,
sha, who made it and when, branch label and pull request, then Fork from this
commit (primary), Set as compare base (secondary, a toggle) and Write a note (secondary).
Who made it is said as in the row (section 17); here a session's title is a link to the session.

**Notes** are what people add by hand. They stand between the head and the first segment, because they
are about the commit and not about one of its sessions. The section is there only when there is a
note or one is being written.

- A note is a box with a hairline ink edge, at most `--layout-measure` wide: the badge "manual note", who
  wrote it ("you" for one's own) and when, and the text as it was typed. It looks the same on a
  commit with sessions and on one without (section 55).
- Under one's own note stand Edit and Delete, both small. Delete asks: "Delete this note? It is gone for
  everybody.", with the first words of the note under the title, and the safe answer "Keep the note"
  (section 27). Nobody else has these buttons.
- *Write a note* opens the form in the same place: "Note text", a text area of four rows, two lines
  ("Add what the conversation does not say. Everyone who can read the repository sees the note once
  this commit is on GitHub." and "Known secret formats are masked before the note is stored."), Save and
  Cancel. The button is away while the form is open. After Save or Cancel the focus goes back to it.
  Leaving with text typed asks first (section 40).

**States.** Default; a label with nothing to show is left out, never shown
empty; loading and error as section 28, inside the card's place.

**Tokens.** `--color-ink`, `--color-ink-soft`, `--font-mono`,
`--font-size-11`, `--line-height-label`, `--letter-spacing-label`,
`--font-size-13`, `--line-height-13`, `--font-size-20`, `--line-height-20`,
`--letter-spacing-title`, `--layout-measure`, `--layout-width-4`, `--space-3`, `--space-4`,
`--border-width-hairline`.

**Keyboard and screen reader.** A `<dl>`; each label is a `<dt>`. The
segment's panel is labelled by its tab.

**Breakpoints.** At 600px and below the card also shows the segment's meta
line (where it ran, "Segment N of M", commands, time), because the chips
hide it.

---

## 19. Conversation

Reference: `app.html` (`.conv`, `.turn`, `.work-disclosure`,
`.subagent-card`, `.commit-cut`, `.masked-secret`); the whole session page is
`session.html`.

**What the conversation shows** is one setting with one control, wherever a
conversation is read: the segmented control (section 12) with Conversation only, Prompts
only and Everything, in that order, at the right end of the conversation's head. On a
commit the head is the sticky toolbar with the label SESSION; on the whole session's
page it is the heading Conversation over a hairline ink rule. Both start on
Conversation only. Opening the whole session from a commit keeps the choice.

**Anatomy.** Under that toolbar:

- **Segment edge**: a dashed box at the top, "Segment 2 &middot; Show from
  the beginning", sha on the right.
- **Tools used**: above the first message of each segment one quiet line, "Used here: MCP 4 &middot;
  Skills 3 &middot; Plugins 2", with the fold's triangle (section 20). It is in `--color-ink-soft` and
  regular weight, so it stays behind the conversation. A number is how many different ones were used.
  A kind that was not used is left out. Opened, it has one row for each kind: its name, and a list of
  the names in mono, each with its number of calls, the most called first ("cxt 12 calls").
- **Turn**: the speaker in mono bold ("user" as an ink-filled tag; "Claude"
  with the agent mark), then reading text (`--line-height-14-read`, at most
  `--layout-measure`).
- **Work disclosure**: "Show the work before this answer (4 steps)", a mono
  underlined toggle; the steps open as a mono list behind a strong ink rule.
- **Sub-agent card**: a hairline ink box, "Asked a sub-agent" and its type, the
  prompt, and "Open the sub-session", which opens its transcript.
- **Commit cut**: a full-width rule where the commit was printed, with its
  title and sha (`role="note"`).
- **Masked value**: a secret removed before upload, shown as an ink-filled
  mono span: "{this is deleted by security policy}".

**States.**

- "Everything" opens every work disclosure and sub-agent card; "Prompts
  only" hides the answers.
- *Tools used* has four states. The line keeps its height, `--layout-target-min`, in the first three,
  so the messages under it never move:

  | State | What shows |
  |---|---|
  | counting | an empty line, and no piece of a skeleton: nobody waits for it. A segment is counted once its head is in sight |
  | nothing was used | the same empty line, for good. No words: "nothing used" is no news |
  | closed | the line |
  | open | the line and the names under it. This is the one time the messages move, because the reader asked for it |

  If it could not be counted, the line stays empty too. A segment that is not open to the reader has no
  line at all.
- Diffs, results, attachments, compaction, interrupted turns, failed steps,
  large messages and calls between agents: section 43.
- Loading, empty ("No conversation in this segment") and error: section 28.

**Tokens.** `--color-ink`, `--color-paper`, `--color-ink-soft`,
`--color-hairline`, `--agent-*`, `--font-sans`, `--font-mono`,
`--font-size-14`, `--line-height-14-read`, `--font-size-12`,
`--line-height-12-read`, `--font-size-11`, `--layout-measure`,
`--border-width-strong`, `--border-style-pending`, `--z-sticky`.

**Keyboard and screen reader.**

- Each turn is an `<article>` labelled by its speaker.
- Disclosures are checkboxes (or `<details>`) with the step count in their
  name.
- The masked value is read as its words.
- The commit cut is a note, so it is announced as a boundary.
- The names under "Used here" are a `<dl>` with a list in each `<dd>`. The line is not announced when it
  has been counted.

**Breakpoints.** The head wraps in both places: when it is narrow, the segmented
control drops under its label or heading, at the left. At 375px its three choices fit
in one row.

---

## 20. Disclosure

Reference: `app.html` (SUMMARY AT THIS COMMIT, Fork's command),
`billing.html` (`details.who`: Who counts as having write access?).

**Anatomy.** A `<summary>` (a mono uppercase label after a small
right-pointing triangle that points down when open, or a secondary button),
and the body under it. The triangle is drawn here, not by the browser: `--size-mark` square,
in the color of its words, `--space-1` before them. A fold that opens with a button has none.
In the side menu `--space-2` follows the triangle, because it stands in the column of the lane
swatches (section 4).
The fold of old commits in the commit graph has its own line and states (section 29).

**States.** Closed by default unless the person opened it before. Open: the
triangle turns by a quarter over `--duration-base`. Hover underlines a text summary. Where its
words are parts that do not break inside (`inline-block`), each part has the underline of its own,
because a line on the whole summary would show only in the gaps between them. Focus
ring outside. In high contrast mode the triangle is `CanvasText`.

**Tokens.** `--color-ink`, `--color-focus`, `--font-mono`, `--font-size-11`,
`--line-height-label`, `--letter-spacing-label`, `--size-mark`, `--space-1`,
`--duration-base`, `--easing-out`.

**Keyboard and screen reader.** Native `<details>`: Enter or Space toggles;
read as expanded or collapsed.

**Breakpoints.** None.

---

## 21. Notices and banners

Reference: `swiss.css` (`.note`, `.note-info` and others), `app.html`
(`.compare-bar`, `.state-note`), `billing.html` (`.notice`), `entry.html` (A notice above
the page, `.above`).

**Anatomy.**

- **Note**: a bold title word, then text; a hairline edge with a bar on
  the left; `--space-3` by `--space-4` padding. Neutral: ink edge on paper.
  With a status: that level's edge, bg and title color.
- **Notice** (billing, a statement about the plan): an ink edge on the
  left and hairline ink rules above and below, `--space-4` padding, with its actions in a row
  under the text.
- **Banner** (the compare bar): a full-width row under the top bar with a
  hairline ink rule, a mono label (COMPARE), the state in words and its actions;
  `role="status"`.
- **Notice above the page**: described below.

**States.** Static; a dismissible notice has a Close button (secondary,
small) and does not come back for the same fact.

**Tokens.** `--color-ink`, `--color-paper`, `--color-panel`, `--status-*`,
`--border-width-bar`, `--border-width-edge`, `--border-width-hairline`,
`--font-size-13`, `--line-height-13`, `--font-size-14`,
`--line-height-14-tight`.

**Keyboard and screen reader.** A note is `role="note"` when it explains;
`role="status"` when it reports a change; `role="alert"` only when it stops
the person (a failed payment). The title word is part of the text, never
color alone.

**Breakpoints.** Actions wrap under the text at 600px and below.

### Notices above the page

What everybody has to know and what is not about the page below. It is one component with
three uses:

| Use | Who sees it | From when to when | At its end |
|---|---|---|---|
| *The band*: the server is down (section 60) | everybody | as long as it is down | the small countdown |
| *A planned maintenance* | everybody | from a week before its start to its planned end | Close |
| *A change of the terms* | people who are signed in | from the announcement on | links to the documents, then Close |

**Anatomy.** The first thing in the page, over the bar and over a public page's slab, as wide
as the window: `--color-panel` ground, a hairline ink rule below, `--space-3` by `--space-6`
around it. The fact in bold, then what follows from it, in one paragraph. It pushes the page
down and covers nothing. The band stays in sight when the page scrolls; the other two scroll
away with it.

- *Where the button stands.* Close is small and stands at the right end, `--space-4` from the
  text and in the middle of its height. It keeps that place on a phone: the text wraps beside
  it. Where there are links, they have a row of their own under the text, and Close is the
  last in it.
- *The order*, when two are there at once: the band, the maintenance, the terms. First what
  holds now, then what is coming, last what can wait. The app shows the band alone, and the
  other two come back when it goes: while the server is down there is one thing to know.

**A planned maintenance** is one line: "**Planned maintenance: Tue, Dec 29, 10:00 &ndash;
10:30 PM GMT+9.** CXTHub cannot be reached meanwhile." The time is in the reader's own time
zone, which is named; the day and the zone are written once. To people who are signed in it
says one thing more: "A cloud session that ends meanwhile may not be sent." That helps only
before the maintenance, when they can still wait with it. What becomes of the rest that cxt
records is not said here: the maintenance page says it (section 60). So the notice is one line
on a laptop, Close included.

**A change of the terms** is one sentence with its date, then the links to the documents, then
Close: "The terms of service change on March 1, 2027." What changes is said on the page the
link opens, at its top. The notice about January 1, 2027 says everything itself. A text that is
already out only changes with a new edition of the notice, which people who closed the one before
see once more, so that everybody has read the same. The rule of one sentence holds from the next
one on.

**States.** There or closed. Closing counts for this one fact: another change of the terms is
another fact, and so are a new edition of its notice and a maintenance that starts at another time.

**Tokens.** `--color-panel`, `--color-ink`, `--border-width-hairline`, `--space-2`,
`--space-3`, `--space-4`, `--space-6`, `--button-height-small`.

**Keyboard and screen reader.** The two that can be closed are a `<section>` each, named by
its bold words; they are there when the page opens, so they are not announced and take no
focus. The band is announced (section 60).

**Breakpoints.** At 960px and below `--space-4` at the sides. At 600px and below the band's
countdown is a line of its own under the text.

---

## 22. Command block and copy button

Reference: `app.html` (`pre.cmd`, the setup address with Copy),
`landing.html` (`.term-cmd`).

**Anatomy.** A `<pre><code>` with a hairline ink edge, `--space-2` by
`--space-3` padding, mono
`--font-size-12`/`--line-height-12-read`, wrapping (`pre-wrap`, breaks
anywhere), at most `--layout-width-5` wide. A copy button (secondary, small) sits next to
the address or under the block.

*Numbered steps* (`account.html`, `.steps`; `app.html`, A new repository) are how commands
are given in an order: the number in bold mono in a column of its own, `--space-6` wide,
and the step beside it, `--space-4` between two steps. A step may hold several parts, such
as a sentence, a command, another sentence and another command. All of them stand beside
the number, `--space-2` apart; nothing goes back under the number. Where a command differs by
system, a short line with a colon stands over each block ("macOS and Linux:"). What the reader sees
after the step comes last, in `--color-ink-soft`, and begins with "You then see:" in bold
(`guide.html`).

**States.**

- Copy: the button reads "Copy"; after copying it reads "Copied" with a
  check mark (en.ts `copied`) until the content changes.
- Without clipboard access the button is not shown: the text can still be
  selected.
- Failure: the button keeps "Copy" and a status line says to select the text.

**Tokens.** `--color-ink`, `--color-paper`, `--font-mono`, `--font-size-12`,
`--line-height-12-read`, `--border-width-hairline`.

**Keyboard and screen reader.** The block is plain text, selectable. The
copy button's name includes what it copies when there are several ("Copy the
setup address"); the result is announced through `role="status"`.

**Breakpoints.** None; long commands wrap.

---

## 23. Movable divider

Reference: `app.html` (`.split`) for the movement, `scrolling.html` for every state
standing still.

**Anatomy.** A hairline ink line between the commit list and the context pane, from top
to bottom. It is always there, on every screen that has the two side by side, and it never
fades, moves or changes its color or width. On it, only when it is wanted, an ink handle,
`--divider-handle-width` by `--divider-handle-length`, with a paper halo of
`--divider-halo-width`. The handle is not a part of its own: it is the thumb of the commit
list's scrollbar (section 57), which comes here and goes back.

- The list ends at the line: its rules, the rule under its head and the selected row's ink
  run up to it. The context pane begins at the line; its rules start there, and its text
  keeps `--space-6` from it.
- What can be grabbed lies over the line and takes no room. It is `--divider-grab-width`
  wide: `--space-2` of it over the list, the rest over the context pane's padding, where
  there is nothing to click.
- The graph column never gets narrower than `--graph-column-min-width`; the context pane
  never narrower than `--layout-pane-min-width`. The split starts at
  `--layout-split-default` percent. The panes stand on whole pixels, so the line and the
  handle stay sharp.

**States.**

| State | Line | Handle |
|---|---|---|
| at rest | shows | hidden |
| pointer over the grab area for `--divider-show-delay` | shows | comes out of the scrollbar |
| dragging, also when the pointer leaves the area | shows | shows |
| focused from the keyboard | shows | shows at once, with the ring round it at `--focus-offset` |
| a screen without hover, wider than 960px | shows | always there, quiet: as large as the thumb, `--color-ink-muted`; under a finger it grows to the handle |

- A pointer that only crosses the line starts nothing. A press does not wait: the handle
  can be grabbed from the first moment, wherever in the area the pointer is, and it moves
  by as much as the pointer does.
- double-click: back to the default split.

**Scrollbar or divider.** The list's thumb stands beside the line, inside the grab area.
What the pointer gets there:

| The pointer is | It gets |
|---|---|
| on the thumb, while the thumb shows because the list scrolls | the scrollbar: the arrow, and a drag scrolls |
| anywhere else in the grab area | the divider: `col-resize`, and a drag resizes |
| anywhere in the grab area while no thumb shows, or while it is the handle | the divider |

- The thumb keeps the pointer as long as the pointer is on it: it does not leave for the
  line under someone's hand.
- The wheel scrolls the pane it is over: left of the line the list, right of it the
  context pane.

**From scrollbar to handle.** One piece that changes, not two that fade.

1. The thumb is where the list's scroll position puts it, or appears there at once.
2. It leaves the list's edge, moves to the middle of the line and grows into the handle on
   the way, over `--duration-slow` with `--easing-in-out`, whatever the distance.
3. The pointer leaves: it goes back to where the list stands now, over `--duration-base`.
   Then it fades, over `--duration-base`. If the list has just been scrolled, the thumb
   stays for its own wait. When the handle goes, only the handle goes.

- A list too short to scroll has no thumb. The handle then grows out of the line in its
  place, in the same time, and shrinks back into it.
- The pointer comes back, or leaves, half-way: the piece turns around from where it is.
- While the piece is the handle, the list has no thumb.
- Less motion: no way and no growing. The handle is there at once and gone at once; the
  wait before it stays.
- Only position, scale and opacity change. To let the piece turn around and the list
  scroll meanwhile, set the new place at once and animate the distance to it down to
  nothing.
- High contrast mode: the list has the system's scrollbar, so the handle grows in its
  place; the line and the handle take the system's text color.

**Tokens.** `--border-width-hairline`, `--divider-grab-width`, `--divider-handle-width`,
`--divider-handle-length`, `--divider-halo-width`, `--divider-show-delay`,
`--duration-slow`, `--duration-base`, `--easing-in-out`, `--color-ink`,
`--color-ink-muted`, `--color-paper`, `--color-focus`, `--space-2`, `--space-6`,
`--graph-column-min-width`, `--layout-pane-min-width`, `--layout-split-default`.

**Keyboard and screen reader.**

- `role="separator"`, focusable, `aria-orientation="vertical"`,
  `aria-controls` naming both panes, `aria-valuenow` in percent with
  `aria-valuemin` and `aria-valuemax`.
- Left and Right move it 2 percent (10 with Shift); Home and End go to the
  limits; Enter goes back to the default.
- The label says what it resizes ("Resize the commits and the session").
- The handle is a drawing: the separator is there for a screen reader and in the tab order
  also while no handle shows.

**Breakpoints.** At 960px and below there is no divider: the list and the
commit are two views, with a back link (section 7) in the commit view.

---

## 24. Show N more

Reference: `app.html` (`.segsw-more`).

**Anatomy.** A secondary small button after a cut list: "Show {count} more"
(en.ts `showMore`). For a list that loads from the server: "Load more"
(en.ts `loadMore`).

**States.**

- default;
- after the press: the rest of the list shows, the button goes away, and
  focus moves to the first row that appeared;
- loading (Load more): section 6;
- nothing more: no button.

**Tokens.** As a secondary button.

**Keyboard and screen reader.** `aria-expanded` and `aria-controls` point at
the list. Focus moves to the first new row so a keyboard user keeps their
place.

**Breakpoints.** In the segment switcher's chips form (600px and below)
every chip shows, so the button is not drawn.

---

## 25. Pricing: plan cards and comparison table

Reference: `pricing.html` (`.plans`, `.plan`, `.cmp`).

**Anatomy.**

- **Plan card**: a column between hairline ink rules, `--card-padding-large`
  inside. It holds:
  - the plan name (section heading);
  - one line on who it is for;
  - the price at `--font-size-24` with its unit smaller, and under it the lines of the price (below);
  - the plan's action, a button as wide as the card: filled on Pro, a line button on the others;
  - on Basic and Pro the free trial (below);
  - mono labels over lists of what it includes.

  The monthly or yearly prices come from a segmented control.
- **The price, annual.** People compare by the month, so the large price is what one month costs, and
  what is really charged stands right under it.

  | Line | Example | Look |
  |---|---|---|
  | the price of a month | $6.67/seat/mo | `--font-size-24`, its unit at `--font-size-14` |
  | beside it, the price of the monthly plan, crossed out | $8 | `<s>`, `--font-size-14`, `--color-ink-muted`; before it the hidden words "Monthly price:" |
  | what is charged | Charged once a year: $80/seat/yr | `--font-size-14` |
  | what is saved | Save $16 a year, against $96 at the monthly price | the same, bold |
  | with a launch offer | First year $56, then $80/seat/yr | the same |

  A month that is no whole sum is rounded to the cent. The sum for the year is never rounded, and it
  is never left out. Monthly has the price and its unit alone, and the first month where an offer
  applies. The lines keep their room in every card, so the buttons of a row stand on one line and
  nothing moves when the interval changes.
- **The free trial.** Under the action a quiet button (section 6), "Try it free for 14 days", and
  under it one line at `--font-size-12` in `--color-ink-soft`: "No card needed. Ends by itself." The
  action of the plan stays first and larger. Enterprise has no trial and nothing in its place. The
  button leads straight to the form on Billing (section 27), without a menu, because the form asks
  for which place. Who is not signed in signs up first and comes to the form then.
- **Comparison table**: a `<table>` at least `--layout-width-5` wide, inside a region that
  scrolls sideways.
  - Column heads are the plans; row heads are bold; group rows are mono
    uppercase labels.
  - The first column, the names of what is compared, stays in sight while the plans scroll
    by (`position: sticky`, `--color-paper`).
  - "No" or "not included" is written in `--color-ink-muted`.
  - Cells are `--table-cell-padding-y` by `--table-cell-padding-x`, with hairline
    ink rules between rows.

**States.** Drawn under "Plan card: other states" on `pricing.html`.

- Hover and focus on a line button invert it.
- Signed in: the words change, not the look: "Go to my repositories" on Free,
  "Choose Pro" on a paid plan.
- *Signed in, "Choose Pro" asks for which place.* It opens a menu as wide as the button (section 9),
  named "Where to buy Pro", with every place this person can buy the plan for: repositories for Basic,
  the personal space and organizations for Pro, enterprises for Enterprise. A place leads to Billing
  with the checkout open for it.

  | The place | Its words at the right | Can be chosen |
  |---|---|---|
  | has no plan | none, or "Trial", or "Cancelled" | yes |
  | has this plan | Subscribed | no |
  | is covered by a plan above it | In Enterprise, In Pro | no |
  | has a plan that a failed payment suspended | Suspended after a failed payment | no |
  | has the plan from the operator | Provided by the operator, or Until and a date | no |
  | is a public repository | Public &middot; free | no |

  Under the places stand a link to make a new one ("New organization") and, where one of them is
  subscribed, "Manage it under Billing". Somebody with no place at all reads one line: "You do not
  manage a repository yet."
- *The card itself keeps its look.* It never says that someone is on this plan: one person can have
  several places with different plans, and when one is subscribed the others are not. The menu says it
  for each place.
- Not on sale: the button is disabled and reads "Not available yet"; the card
  stays.
- Prices still loading: the built-in list shows at once; nothing jumps.

**Tokens.** `--color-ink`, `--color-paper`, `--color-ink-muted`,
`--font-size-24`, `--line-height-24`, `--button-height-touch`,
`--letter-spacing-title`, `--font-size-14`, `--line-height-14`,
`--font-mono`, `--font-size-11`, `--letter-spacing-label`,
`--border-width-hairline`, `--color-ink-soft`, `--font-size-12`, `--line-height-12`,
`--font-weight-bold`, `--button-height-large`.

**Keyboard and screen reader.**

- Each card is a `<section>` labelled by its name.
- A crossed-out price is read after the hidden words "Monthly price:", because `<s>` alone is not
  read out everywhere.
- The button of the trial carries the plan in its name, in hidden words: "Try it free for 14 days
  (Pro)". Two buttons with the same words stand on the page.
- In the menu of places the words at the right belong to the item's text, so a place is read with
  how it stands: "acme-labs, Subscribed".
- The table has `<th scope>` on both axes; an empty corner cell holds
  visually hidden words ("Plan feature").
- The scrolling region is `role="region"`, focusable, with a label ("Table of
  what each plan includes"), so it scrolls with the arrow keys.

**Breakpoints.** Four cards in a row above 1199px; two by two at 1199px and
below; one column, each card between ink rules, at 800px and below. The table
keeps its width and scrolls, with the sign of section 41.

---

## 26. Billing: summary, seat stepper, storage meter

Reference: `billing.html` (`.sumline`, `.total`, `.stepper`, `.meter`,
`.repo-list`, "Seats: other states", "Subscription: other states").

**Anatomy.**

- **First block**: the next payment. A mono label, the amount at the display size, the
  date, then what it is for ("acme-labs: Pro", "6 seats &middot; Monthly"), how it is
  paid and where the receipts are.
- **Each space** on its own: its name and plan as a heading, the *status row*, the next
  payment with its sum ("6 seats × $8/mo = $48/mo"), Seats, Storage, its repositories,
  and at the end Cancel subscription.
- **Plans stopped because of a deletion**: after the reader's own spaces and before "Compare the
  plans", only when there is one (below).
- **Status row**: one badge for how the subscription stands, then plain words for the
  interval and the offer ("Monthly", "Launch offer"). A trial has its own row (below).
- **Seat stepper**: a component of its own, used here and in the checkout (section 27).
  A hairline ink box `--stepper-height` tall: a minus button, a number field, a plus
  button. The buttons are squares of that height; the field is `--size-media` wide,
  mono, `--font-size-18`, between hairline ink rules. A number can be typed, because up
  to 1,000 seats can be bought.
  - Above it the count of people with write access and the fold "Who counts as having
    write access?" (section 20).
  - The change and its price show under it in an `aria-live="polite"` region, with its
    actions: Change seats at PayPal (primary) and Keep 6 seats (quiet). They are there
    only while the count differs from what is paid for.
- **Storage meter**: a bar `--meter-height` tall in a hairline ink box.
  - The used part is ink; parts of the total are told apart by
    `--color-ink-soft` and `--color-ink-muted` fills, with a key in words.
  - "21.4 GiB of 60 GiB" is written beside it.
- **Repository list**: name (mono), plan, hint, and a meter for each private
  repository.

**States of the stepper.**

| State | Look and behavior |
|---|---|
| usual | hover or focus on minus or plus inverts that button; the ring goes round the whole stepper at `--focus-offset` |
| at the least | minus keeps its place and its focus, with `aria-disabled="true"`: `--color-ink-muted`, no hover, a press does nothing |
| at the most | the same for plus |
| not a number, or less than the least, while typing | the field keeps what was typed; the amounts are those of the least, which the count becomes when the field is left, so nothing jumps |
| more than can be bought | the typed count stays; a warn note under it says "This many seats cannot be bought here." with a link to contact; the action is not offered, and in the checkout it is disabled |

**States of a subscription.** The badge says how it stands. A note (section 21) says what
happened and what to do about it. Neither takes the place of the other.

| State | Badge | What else shows |
|---|---|---|
| in order | Subscribed, ok | the next payment |
| with the launch offer | Subscribed, ok | "Launch offer" in plain words in the status row |
| suspended after a failed payment | Suspended after a failed payment, bad | the heading names Free, which now applies; a bad note says whose problem it is, that nothing is deleted, and what to do; no next payment |
| covered by the plan of the enterprise above | Subscribed, ok | one line that says where the plan is changed: "Included in its enterprise's Enterprise subscription. Change or cancel it on the enterprise's plan." No next payment and nothing to press |
| the person who pays is no longer an owner | Subscribed, ok | a warn note: another owner should take it over, and how |
| ended because an enterprise's plan took over, with a refund | none | an info note with the date and the amount refunded |
| several subscriptions | each its own | the first block shows the payment due first, never a sum, and says how many more there are |
| no amount from the server | as it stands | the date takes the amount's place, at `--font-size-24`, with the seats; the sum is left out, never shown as zero or a dash |

**A trial is a state of a plan, not a subscription.** The heading names the plan as usual
("acme-labs: Pro"), and the status row says that it is tried.

| State | Badge | What else shows |
|---|---|---|
| running | Trial, info | beside it "9 days left"; under it "Ends by itself on January 21, 2027. Nothing is charged." |
| its last three days | Trial, warn | "3 days left", on the last day "Ends today"; the same line; and at the top of the card a warn note (section 21) |
| just started | Trial, info | an ok note with `role="status"` at the top of the card: "Your trial of Pro has started. It runs until January 21, 2027, and nothing is charged." Further down, a row "Where to begin" with the pages of the guide that fit the answers |
| ended, for two weeks | none | under the heading, which names Free again, one line at `--font-size-12` in `--color-ink-soft`: "The trial of Pro ended on January 21, 2027. Nothing was charged, and nothing is deleted." After that only its first sentence stays |
| can be tried | none | a line button "Try Pro free for 14 days", after the one that subscribes, and beside it "No card needed. Ends by itself." |
| nothing left to try | none | no button. Who came from the plan card to try it reads an info note that says why, and what is possible instead |

- No next payment, no seats and no cancel button: there is nothing to pay and nothing to cancel.
  Storage shows as with the plan.
- *The note of the last three days* says the date, what the place falls back to, and which repositories
  hold more than that: "The trial ends on January 21, 2027. After that acme-labs is on Free: 1 GiB for
  each private repository. Nothing is deleted. 2 repositories hold more than that. They can take
  uploads for 7 more days." It has no button of its own: the one that subscribes stands in the card.
- *The note that it has started* stands inside the card of what was started, because a trial starts
  in place and the page does not change. The focus goes to the name of that place.
- Subscribing ends the trial. The checkout says so before the button: "Your trial ends when you
  subscribe. The 9 days left are not added."

**The section Plan in the settings** of an organization and of an enterprise (`organization.html`) names
the plan and leads to Billing, because a plan is bought, changed and cancelled in one place only. It
has the name of the plan in bold, its status row, the line that says why there is nothing to cancel
here, where there is one, and the link "Open billing". Where the plan can be tried, a link to the form
on Billing stands before it. The section has no button that buys or ends anything.
Only those who manage the plan see the section.

**Plans stopped because of a deletion** (`.repo-list` with `.paused`). When a repository, an
organization or an enterprise is deleted, nobody manages it any more, but one account still pays for
its plan. That account sees the plan here and can cancel it. Nobody else sees it, and without such a
plan the section is not there.

- The heading is that of a space, "Plans stopped because of a deletion". Under it: "Nothing is
  charged while the repository, organization or enterprise is deleted. Only you see this list,
  because you pay for these plans."
- A row has the address in mono and the plan in bold at the right end; under them a warn badge with
  the kind and the interval in plain words; then one sentence; then Cancel subscription, quiet, where
  there is something to cancel. For a screen reader the button also says the address.

| It is so | Badge | The sentence | Cancel |
|---|---|---|---|
| the payments can go on | Payments stopped | "If it is restored before {date and time}, the plan comes back, and the payments go on from then if you have access to it. If it is not restored, the subscription ends by itself." | yes |
| PayPal had stopped it before the deletion | Payments stopped | "PayPal had already stopped this subscription before the deletion. If it is restored before {date and time}, it comes back like that. If it is not restored, the subscription ends by itself." | yes |
| cancelled already | Not renewed | "Nothing more is charged. If it is restored before {date and time}, the plan comes back until then." | no |

*Its sheet* (section 27) has the title "Cancel the subscription?" and under it the address of what
was deleted, in mono. Its buttons are "Cancel subscription" and "Keep {plan}", which has the focus.

| Part | What it says |
|---|---|
| Now | "The subscription ends at PayPal, and nothing more is charged." |
| If it is restored before {date and time} | "The plan comes back until then and is not renewed. After that, whoever manages it can subscribe again." |
| What was deleted | "It stays as it is, and can be restored as before." |

While it is cancelled the button says "Cancelling&hellip;". A refusal is a note under the button
(section 21). Then the row stays, with "Not renewed" and without a button.

**Other states.**

- Meter: at the limit, a status note says what stops ("take no new uploads")
  and what stays ("Nothing stored is deleted").
- Short of seats, payment refused, loading, not available, no access: notes
  and page states (sections 21, 28).
- Too few seats or bundles: once the payment day has passed, the note no longer names it. For bundles
  it then says that the enterprise's settings cannot change until they are approved; for seats it
  says that nothing is locked, as before.

**Tokens.** `--color-ink`, `--color-paper`, `--color-ink-soft`,
`--color-ink-muted`, `--color-focus`, `--status-*`, `--font-mono`,
`--font-size-14`, `--font-size-18`, `--line-height-18`, `--font-size-24`,
`--line-height-24`, `--font-size-72`, `--line-height-72`,
`--letter-spacing-display`, `--font-size-43`, `--line-height-43`,
`--stepper-height`, `--size-media`, `--meter-height`, `--focus-offset`,
`--border-width-hairline`, `--font-size-12`, `--line-height-12`.

**Keyboard and screen reader.**

- The stepper is a `role="group"` named "Seats for acme-labs". The buttons are "One seat
  fewer" and "One seat more"; the field is `type="number"` with `min` and `max` and the
  group's name, so the arrow keys change it. Tab goes minus, field, plus. The hint with
  the least count is its `aria-describedby`.
- After a subscription is cancelled its button is gone. The focus goes to the name of the space, or
  to the address in the row (`tabindex="-1"`), and no frame is drawn there (section 1).
- The meter is `role="meter"` with `aria-valuemin`, `aria-valuemax`,
  `aria-valuenow` and `aria-valuetext` ("21.4 GiB of 60 GiB").

**Breakpoints.** At 960px and below the summary's figures sit two by two.
At 800px and below the page's side column moves above the content, each row
stacks its heading over its body, and the amount due uses `--font-size-43`.

---

## 27. Sheet

Reference: `billing.html` (`dialog.slip`: Cancel the subscription?, Subscribe to Pro).

**Anatomy.** A centred box at most `--sheet-width` wide (`--space-7` less than
the viewport), with a hairline ink edge, `--sheet-padding` inside and
`--color-paper` ground, over a `--color-scrim` backdrop at `--z-sheet`: a title at
`--font-size-24`, the body, and two large buttons (section 6) of the same size in one
row. There are two kinds.

| | Ends or removes something | Buys or does something |
|---|---|---|
| title | a question ("Cancel the subscription?") | the action ("Subscribe to Pro") |
| body | what happens, as a `<dl>`: until when, after that, always | what is chosen, then what it costs |
| first button | the action, a line button ("Cancel subscription") | the action, primary ("Pay with PayPal") |
| second button | the way out, primary; it says what stays ("Keep Pro") | the way out, secondary ("Cancel") |
| focus on opening | the way out | the first field; never the button that pays |

**Before something that cannot be undone, a sheet asks.** This is the one rule for every
such question. The section of a screen says when it asks; how it asks is said here.

- The title is the question and names the thing. Where the title is always the same ("Cancel the
  subscription?"), a line right under it says which one is meant: its address, or what tells it from
  the others (sections 48 and 49). The same button often stands in several rows, and only here can
  somebody notice that it was the wrong one.
- The body says what stops or is lost, and what is still possible afterwards.
- The first button does it, in the words of the button that led here. It is a line button.
- The second button is the safe answer, filled, and it has the focus. It says what stays,
  not only "Cancel": "Keep Pro", "Keep the link", "Stay here". The table below has the words.
- *Deleting for good* also wants the name typed. Then the focus begins in that field and not
  on the safe answer: the first button is off until the name matches, so nothing can happen by
  accident. What can be restored needs no typing (section 48).
- Escape, a press beside the sheet and Enter right after it opened all leave everything as
  it is.
- A row of a list may ask in place, in a box inside the row (section 45): the same words,
  the same two buttons, the same focus.

*The words of the safe answer.* Every question has its own; there is no word that stands in when
none was given.

| Question | Safe answer |
|---|---|
| Cancel a subscription, also that of something deleted | Keep and the plan: Keep Pro |
| Leave an organization; leave a repository | Stay in the organization; Stay in the repository |
| Remove a person from a repository, an organization or an enterprise | Keep the member |
| Remove a person who stayed behind, in a row that has its own button Keep (section 48) | Decide later |
| Remove from a team | Keep in the team |
| Take an organization out of an enterprise | Keep the organization |
| Disable an identity connection | Keep the connection |
| Release a domain | Keep the domain |
| Remove a group mapping | Keep the mapping |
| Remove the retention period | Keep the retention period |
| Release a legal hold | Keep the legal hold |
| Unlink or disconnect GitHub; remove the link of a GitHub repository or team; disconnect an MCP application | Keep it connected |
| Decline or cancel an invitation | Keep the invitation |
| Revoke a token; revoke an invite link | Keep the token; Keep the link |
| Delete, also when it can be restored; delete for good | Keep it |
| Delete a note | Keep the note |
| Leave a page with unsaved changes | Stay here |

*A safe answer never has the word of another button in the same row that does something.* It changes
nothing, and the other button does. Where a row has its own button Keep, which settles that the
person stays, the question before Remove cannot answer "Keep the member": it would promise the same
and settle nothing. It says "Decide later".

An action that gives or adds something keeps "Cancel", because nothing is lost that could be named:
accept a repository and move it, join, map a group, turn a policy on, verify a domain, restore.
Archiving a session keeps "Cancel" too, and Archive is the filled button: the session is only
hidden, and Restore brings it back. So do renaming, transferring, and every form that creates or
saves something.

Leaving a page with unsaved changes loses something too, so it asks the same way
(section 40).

**A purchase is always a sheet**, not a fold in the page: it has its own beginning and
end, and nothing behind it can change meanwhile. The checkout, in this order:

1. what could stop the payment, as an info note (PayPal's limit in some countries);
2. for which space;
3. Monthly or Annual, a segmented control;
4. Seats: the stepper (section 26), the least count, and the fold "Who counts as having
   write access?";
5. the storage that comes with it;
6. what is charged, as a `<dl>`: "Charged today" at `--font-size-24` under a strong
   ink line, then what comes later with its sum. The launch offer is an ok badge beside
   the amount it explains;
7. what going on accepts, with the two documents;
8. Pay with PayPal, Cancel.

**A form in a sheet** may be longer than the window. The form that starts a trial is: about 1,600px on
a phone (`billing.html`, Try Pro free for 14 days). It is a sheet of the second kind, in this order:

1. for which place, as text, or as a select when there are several;
2. what happens, as a list: nothing is charged, it ends by itself and when, nothing is deleted, what the
   plan holds;
3. the questions under a heading that says how many there are, made as in section 56;
4. what becomes of the answers, with a link to the privacy policy;
5. the consent to advertising, which is optional (section 37);
6. a refusal or a failure, when there is one;
7. Start the trial, Cancel.

- *The sheet scrolls as a whole*, its title too. Nothing in it scrolls by itself.
- *The actions do not stay in sight.* Starting accepts what is said above the button, so the reader
  comes to the button past the notice and the consent. A row that is always there would invite a
  press before the questions are answered, and on a phone with the keyboard open it would take the
  room that the fields need.
- *The way out is at both ends.* A sheet that is longer than the window has Close, a small line
  button, at the right end of the title's row. So nobody scrolls through a form to leave it. Cancel
  at the end stays. Escape and a press beside the sheet close it too, but the one needs a keyboard
  and the other a margin that a phone hardly has.
- *Sending*: the fields are off, the button says "Starting&hellip;" and keeps the focus (section 6).
- *Closing* asks first when something was typed, as in section 40. *While it is being
  sent* the question is another, because closing does not stop it: "Close the form?", then "It
  has been sent, so the trial may start all the same. Settings &gt; Billing then shows it." Its
  buttons are Close and "Stay here".
- *It failed, and trying again can help*: a bad note over the buttons, and with it "Your answers are
  still here." The first button tries again.
- *It was refused, and trying again changes nothing* (already used, closed meanwhile, covered by a plan
  above): a bad note with `role="alert"` and one button in it, "Close and read the plans again". It
  closes the sheet and reads the plans anew, so that the card says how things stand.

**States.** Opens over `--duration-slow` with `--easing-out` (at once under
reduced motion). Scrolls inside itself when taller than the viewport. The page behind it
does not scroll while it is open. Where its scroll bar took room, the room stays, so nothing moves
sideways: `scrollbar-gutter: stable` on the page, set when the sheet opens and taken back when it
closes. On a page that fits its window there was no bar, and the same rule would make room for
one, so there it is not set. In the checkout the
amounts change with the interval and the seats, in an `aria-live="polite"` region; while
the payment page opens, the first button is loading (section 6); a refusal is a note above
the buttons and what was chosen stays.

**Tokens.** `--color-paper`, `--color-ink`, `--color-scrim`, `--z-sheet`,
`--sheet-width`, `--sheet-padding`, `--font-size-24`, `--line-height-24`,
`--letter-spacing-title`, `--button-height-large`, `--button-height-touch`,
`--duration-slow`, `--easing-out`, `--border-width-hairline`, `--border-width-strong`,
`--button-height-small`.

**Keyboard and screen reader.**

- A modal `<dialog>` (or `popover`) labelled by its title.
- Focus moves into it on open, as in the table (`autofocus`). Tab stays inside.
- Escape closes it, and focus returns to the button that opened it. Nothing is bought or
  ended by closing.
- Use it in place of the browser's `confirm()`.

**Breakpoints.** It is never wider than the viewport less `--space-4` a side.
At 800px and below its padding is `--space-6` by `--space-4` and its buttons are
`--button-height-touch` tall.

---

## 28. Page states: loading, empty, error, no access

Reference: `loading.html`, `app.html` (`.state-view`, `.pane-state`, the page-state
switch), `billing.html` (`.state-loading`, `.state-error`, `.state-denied`).

Each state replaces the content of the region it belongs to (a page, a pane,
a card) and keeps the region's heading, so the person knows where they are.

**Loading**

Reference: `loading.html` (every piece and shape beside its content), `app.html` (Show this
page: Everything is read, Only the commits are there, Nothing is there yet).

*Which of the two.* A page or a part that is being opened, and whose shape is known, gets a
**skeleton**. It gets **one line of text** when the shape is not known, because the answer
decides what will stand there (a link from an account e-mail, an invitation, a connection
request, a request to change a setting). A wait that the person has started (Save, Refresh,
Load more) is told by the button (section 6). What is there already is never replaced by a
skeleton: while it is read again, the old stays until the new has come.

*When.* Before `--delay-loading` is over nothing shows, neither the skeleton nor the line, but
the room is held from the start. There is no least time: what has come shows at once, and never
waits for the sake of bars. Prefers-reduced-motion does not change the wait.

*The pieces.* A skeleton is the content's own markup with pieces in place of the words. So it
takes the content's room at every width, it follows when a size of the content changes, and a
new page needs no new drawing.

| Piece | Stands for | How |
|---|---|---|
| `.sk` | the skeleton | on the content's own element (a list, a row, a head), or on one piece alone; `aria-hidden="true"`; holds the wait |
| `.sk-line` | a line of words, a number | as high as a line of the text it stands in; the bar fills its middle half. As wide as the likely words it holds, which are not seen, or a percentage given on the piece |
| `.sk-text` | running text | on the paragraph; each `.sk-line` in it is a line |
| `.sk-box` | what has an edge: a badge, a button, a field, a card, a switch, a meter | beside the part's own class, with its real words inside, unseen, so that it is as wide as it will be in every language |
| `.sk-full` | what is filled: an avatar, a branch's square | beside `.sk-box` |

All are `--color-hairline`; on the slab `--color-slab-rule`. On a
chosen commit row they are a quiet part of `--color-ink-muted`.

A skeleton inside another has no wait of its own (`.sk .sk`): it is seen and gone with the outer
one. Otherwise it would begin to wait when it is drawn, and show later than what is around it.

*What is known is written.* Headings, labels, hints, the column heads of a table, and the names
that are in the address (the owner, the repository, the user name) are text from the start.
Only what the server has to say is a piece. A number that is still being counted is a
`.sk-line` of two digits, never a 0: a 0 is an answer. "No branches" and every other empty
state wait for the answer too.

*The shapes.*

| Shape | Made of |
|---|---|
| Commit row and list | one lane, straight, with a node on every row, in the hairline color; subject, sha, author and time, sessions; the first row has a label. No branches are invented |
| Session row | title; agent; person, time and commands |
| Row of a settings page | name, line, button |
| Person | avatar, name, role |
| Conversation | a person's message of two lines, an answer of three, once more with one and four |
| Table | its real head; a line or a badge in every cell. Columns may settle sideways when the words come, rows do not move |
| Card in a grid | name and badge, address, a line, a line |
| Form section | real labels and hints; the field, the switch and the button as frames |
| Head of a profile, an organization, an enterprise | avatar, name, address, badge or button |
| Head of a repository | both names; the visibility as a frame. Tabs that depend on the role come with the role |
| Numbers | the real labels, a line for each number; a meter is its track, not filled |
| Token activity | the numbers, and one bar for each day of the week in place of the days |

*How many rows.* As many as the number says, when it is known (a tab's count), at most eight. A
list that fills its pane or ends the page: eight; what finds no room is cut off, and a skeleton
is never scrolled. A list of unknown length with something under it: three. Cards: one row of
the grid, at most three. Of the segments of a commit one is drawn, since most commits have one.

*When fewer come*, the region keeps the skeleton's room for as long as the page is open, if
something stands under it (`.sk-room`), so that this does not move up; an empty state stands in
that room too. A list with nothing under it just ends. *When more come*, the list grows once,
downward.

*When a part comes late.* Each part shows as soon as its own answer is there, in its own room.

- What is there does not change its size. A commit row holds the place of its sessions from the
  start (section 17).
- The row that is chosen or has the focus, and the first row in sight of a list that was
  scrolled, stay where they are on the screen: measure the row before and after, and scroll the
  list, or the page where the page scrolls, by the difference. Do not leave it to the browser:
  not every browser holds the scrolled place, and at the top of a list none does.
- "Committed, not pushed yet" comes with the sessions, above the commits. It pushes the list
  down only while nobody has chosen a row, focused one or scrolled.

*Movement.* None: no shimmer, no pulse, no fade. A page can show finished rows beside a part
that is still read, and movement would pull the eye to the part with nothing in it.

*Screen readers.*

- One `role="status"` for the page. It is in the page from the start, and empty. "Loading
  sessions&hellip;" goes into it once `--delay-loading` is over, and it is emptied when the last part
  is there. Nothing is said for each part that arrives.
- Each region that has nothing yet carries `aria-busy="true"`, and loses it with its own
  answer. A list that is there is not busy because its sessions are still read.
- With a skeleton **the words are for screen readers only** (`.vh`). This replaces the earlier
  rule, that the words are visible as well: a visible line takes room that the content does not
  take, so the content would jump, and the headings and shapes already say it. Where there is
  one line of text, the line is visible and is itself the status.

*Forced colors.* Lines and frames are drawn in `GrayText` and the words inside stay unseen.

**Asking again**

- A server that stays silent is asked again before anything is said about it: a notice
  must not flash up for a short break. Reference: `notfound.html` (`.checking`).
- Meanwhile the page is the bar with the logo alone, and one quiet line in the middle,
  "CXTHub is not answering. Trying again&hellip;", in `--color-ink-soft`, `--space-8` below
  the bar, `role="status"`.
- No button, no spinning icon and no count of the tries.
- When the server stays silent, the maintenance page follows (section 60).

**Empty**

- What is missing, in bold ("No commits yet.").
- Why, as a hint ("Commits appear once CXTHub has read this repository on
  GitHub.").
- What to do: numbered steps with command blocks (section 22), or one
  primary button. A new repository shows first how to install cxt, on macOS and Linux and
  on Windows, all in step 1, then the line to run.

**Error**

- A note with `--status-bad-*` and an edge on the left, `role="alert"`.
- The title names the thing that failed ("Segments"), then what happened and
  what to do ("Try again in a moment.").
- A Retry button: primary when the whole page or pane failed, small and
  secondary inside a note in a page that otherwise works.
- Technical detail goes in a disclosure ("Details"), in mono.

**No access**

- A neutral note: "No access", then "You don&rsquo;t have permission to see
  or change this." (en.ts).
- Navigation the person cannot use is removed, not disabled.

**Tokens.** `--delay-loading`, `--color-hairline`, `--color-slab-rule`, `--color-ink-muted`,
`--color-ink`, `--color-ink-soft`, `--status-bad-text`, `--status-bad-bg`, `--status-bad-edge`, `--space-8`,
`--border-width-edge`, `--font-size-24`, `--line-height-24`,
`--font-size-14`, `--line-height-14-read`, `--layout-measure`.

**Keyboard and screen reader.** Status and alert roles as above. Focus is
not moved by a state change, except that a Retry button keeps focus while it
runs.

**Breakpoints.** Padding `--space-7` at full width; `--space-6` by `--space-4`
at 960px and below.

---

## 29. Commit graph

The drawing rules, specimen sheets in both themes, and the segment
switcher's states are on the rules page:
`explorations/2026-12-juice/swiss/graph.html`.

**What this spec fixes.**

- **Lanes**: `--lane-main` and `--lane-1` to `--lane-7`, given in order,
  with `-on-ink` versions for an ink fill. Each holds 3:1 on paper and on the
  mark tint in both themes. Lanes are lines and swatches, never text.
- **Lines**: `--graph-line-width`, and `--graph-old-line-width` for what a rebase left.

  | Line | Meaning |
  |---|---|
  | solid | a parent, or merged work: from a merge or a squash to the branch's newest commit |
  | thin and gray, dashed (`--graph-link-dasharray`) | from the commits before a rebase or a force-push up to the commit that took their place |
  | thin and gray, solid | between those old commits, and on down to the commit their branch started from |
  | round dots (`--graph-pick-dasharray`, round line caps) | to the commit a cherry-pick came from |
  | short dashes (`--graph-cut-dasharray`) | the lane goes on below what is loaded |

  The gray is `--graph-old-color`, `--graph-old-on-mark` on a highlighted row and
  `--graph-old-on-ink` on the selected one.
- **Arrowhead**: where a squash takes work in, and where the dashed line reaches the new version.
  `--graph-arrow-length` by `--graph-arrow-width`, its tip `--graph-arrow-gap` from the node, in
  the color of its line. It shows only where the line has room for it and for a piece of line at
  least half as long as it is wide. A real merge has none: its ring says it.
- **Nodes**, filled with `--graph-ground` or with their lane:
  - a commit (`--graph-node-commit-shape`, `--graph-node-commit-size`): a dot
    filled with the lane;
  - a merge commit (`--graph-node-merge-shape`, `--graph-node-merge-size`): a ring
    `--graph-node-merge-ring-width` wide around a dot of
    `--graph-node-merge-dot-size`;
  - a squash (`--graph-node-squash-shape`, `--graph-node-squash-size`): one large dot with the
    number of commits it was made of, in `--font-mono` bold, `--graph-count-font-size`, in the
    color of the row's ground. The number shows from 2 to 99. One commit has none, and three
    digits do not fit; the label says the number in every case. The number is text, so **the dot
    has `--lane-main` on every lane**, also when the pull request went into another branch;
  - work merged by a rebase: plain dots, because the copies are plain commits;
  - the end of an open pull request (`--graph-node-open-shape`, `--graph-node-open-size`): a
    ring, as wide as `--graph-node-merge-ring-width`;
  - the end of a pull request closed without a merge (`--graph-node-closed-shape`,
    `--graph-node-closed-size`): a cross;
  - a commit from before a rebase, and a closed fold of them (`--graph-node-old-shape`,
    `--graph-node-old-size`): a small gray dot;
  - the head of a branch (`--graph-node-head-shape`, `--graph-node-head-size`)
    is drawn as its commit; the head label says it is the head;
  - not on the remote (`--graph-node-pending-shape`,
    `--graph-node-pending-size`): hollow, outlined with
    `--graph-pending-dasharray`.
- **Node states**: a ring at `--graph-ring-offset` around the node, which itself does not change.
  Selected: `--color-paper`, `--graph-ring-width`. Focused: `--color-focus`, the same width.
  Highlighted: ink, `--graph-highlight-ring-width`. The ring takes the place of an arrowhead.
- **Geometry**: `--graph-lane-width`, `--graph-lane-min-width`, `--graph-lanes-max-width`
  (room for the lanes, below), `--graph-node-offset-y`,
  `--graph-row-height`, `--graph-row-height-two-line`,
  `--graph-relation-line-height` (added when a row names its newer version; the node stays level
  with the first line, however many there are), `--graph-fold-height`,
  `--graph-fold-node-offset-y`, `--graph-fold-start-height` (below),
  `--graph-column-min-width`.
- **Labels**: `--graph-label-*` (section 14).

**Squash.** One line for each branch, not one for each commit. It leaves the branch's newest
commit upward and ends with the arrowhead at the large dot. The branch's own commits stay in the
list: regular subject, "part of #42".

**Rebase: one fold for each branch.** A rebase moves a whole branch, so the drawing shows the
whole branch. Its old commits leave the list together and stand in one fold under the oldest
commit of the new version. There is never one fold for each commit.

- *Closed* it is one line, `--graph-fold-height` high: "Branch before the rebase &middot; 2
  commits &middot; 3 sessions". Sessions are left out when there are none. After a force-push that
  changed something else it says "Branch before the force-push". A small gray dot stands beside
  the line, `--graph-fold-node-offset-y` from its top, at the place of the next lane, and a short
  dashed line leads from it up to the commit. The dot stands in the room before the words, so the
  text of the commit and of the fold does not move.
- *Open* it begins with "Started from b05d185abb", `--graph-fold-start-height` high, with a link.
  Then come the old commits, newest first, each with "Rebased as 71be5df729" (after a force-push
  "Newer version: b7d90473f5"). A thin gray line joins them and goes on down, through the rows
  below, to the commit the old branch started from. The dashed line now ends at the newest of them.
- *That line has its own place*, right of every lane it passes. Opening a fold moves no other
  lane and changes no color. Only the text of the rows it passes moves right, by one lane, and
  the text in the fold is in line with it.
- *Several old versions* are still one fold: "Branch before the rebase &middot; 2 versions
  &middot; 4 commits &middot; 4 sessions", newest first. Each begins with "Version 2 &middot;
  started from 1fd85eea9a". Only the oldest version's line goes on down. The line of any other
  ends at its last commit, and the words say where it started.
- *The starting commit has no row below* (not loaded, or further up): no line goes down. The words
  stay, and they are a link only when the commit can be opened.
- *Merged by rebase*: the same fold, under the oldest copy on main.
- *A long branch*: every commit shows, nothing scrolls inside the fold, and there is no "Show N
  more". After more than ten commits the fold ends with a quiet button, "Hide these 12 commits",
  that closes it and moves the focus to its line.

| The fold's line | Look |
|---|---|
| default | paper, `--color-ink`, `--font-size-12`; a triangle before the words (section 20) |
| hover | the words underline, each part for itself (section 20) |
| focus-visible | the ring inside, around the whole line |
| marked | `--color-mark-tint`, and the reason in bold words at its end: "same segment" |
| selected | none: the line never turns to ink |

- *What opens it*: the reader; and selecting an old commit, following a link to it or finding it
  by search. It stays open until the reader closes it. Pointing at something related only marks the
  line, and so does choosing a branch or a pull request in the menu when one of its commits is
  inside.
- *A branch name that was left behind* stands at the end of the fold's line, as text.
- *Keyboard and screen reader*: a native `<details>` in the list item of its commit, below the
  commit's link. The `<summary>` holds no link. A hidden "Check the signature of each webhook:"
  before its words says whose fold it is. Tab goes from the commit to the line of its fold, and
  into the fold only while it is open.
- *High contrast mode* draws a border that is transparent elsewhere. The row above a fold has none to
  show, so there it gets `border-bottom-color: Canvas`.
- *At 375 px* each part of the line stays together and the dot stays at the end of its line. The
  second line begins under the words. Only a branch name may break. The gray line has room beside
  four lanes.

**Room for the lanes.**

- Lanes stand `--graph-lane-width` apart as long as all of them fit into
  `--graph-lanes-max-width`. When there are more, all stand closer together, evenly.
- They never stand closer than `--graph-lane-min-width` that way. When even that is too wide,
  the first eight keep this distance and the others share the room that is left: nearly every
  row uses only the first ones, and those are the lines people follow.
- A row's text begins beside the lanes that *this row* draws, a line that only passes it
  included, and not in one column for all rows. So a busy stretch of the history does not
  push the other rows away from their graph. The lanes take the room up to the last one drawn
  and as much again as the first one has at its left; then `--space-3`, at 960px and below
  `--space-2`.
- The sample list on the landing page is short and keeps one column.

**Rules that matter most.**

- Never color alone: every relation the graph draws is also written in the
  row.
- The rail is `aria-hidden`.
- Merged work says so in its row: "Squash-merged #40 &middot; 2 commits". An
  old or a picked commit names the other one: "Rebased as", "Newer version",
  "Cherry-picked from", "Cherry-picked as". Where a commit names its own old one, it says "Before
  the rebase" or "Before the force-push": readers did not understand "earlier version".
- A label may name several commits: "Cherry-picked as b8801de, 5c92e07, e13a4f6, 07bd52c". It
  goes on in a new line inside its box, and the box is never wider than its row. A commit is not
  broken, and a comma stays with the commit before it, so no line begins with one. Each commit
  that is a link is `--layout-target-min` high.
- At 960px and below the lanes keep their distances and the list takes
  the screen.

The drawing follows cxthub's own graph at `ac25de80`. What cxthub decides is in
section 61.

---

## 30. Activity heatmap

Reference: `profile.html` (`.hm`, `.hm-box`).

**Anatomy.** A figure of how many tokens a person's agents wrote each day.

- Head: the title "Token activity" and a segmented control (section 12):
  Calendar, Weekdays, Months.
- A summary line, then four figures in a `<dl>`: Total, Active days, Longest
  streak, Current streak.
- **Calendar**: one column a week, one row a weekday. Month names above, Mon,
  Wed and Fri at the left. A cell is `--heatmap-cell-size` square,
  `--heatmap-cell-gap` apart. The weekday names keep their place on `--color-paper`
  while the weeks scroll behind them; the month names move with the weeks.
- **Weekdays**: one row a weekday, one cell a month; the row's head gives its
  total ("Mon &middot; 5.1M").
- **Months**: one small calendar for each month, side by side, wrapping.
- Foot: who sees this, and the key from Less to More.

**Levels.** `--heat-0` (none, with a hairline `--color-hairline` edge) to
`--heat-4` (the most). They run from the ground toward ink, so they turn over
with the theme. `--heat-1` and `--heat-2` are fainter than 3:1 on paper on
purpose; the number is therefore always in words too, in the cell's name and in
the tip. Never use the heat levels for anything but an amount.

**States.**

- hover or focus on a day: the tip shows above the cell, or below it when the
  top bar is in the way: an ink box, the amount in bold, then the date in
  `--color-on-ink-soft`; focus also draws the ring;
- loading: the numbers as lines, and one bar for each day of the week (section 28);
- error: a note with "Retry token activity";
- empty: "No tokens" and, on your own profile only, how the counts appear;
- hidden from others: only you see it, with a line that says so and a link to
  the setting; other people see nothing at all.

**Tokens.** `--heat-0` to `--heat-4`, `--heatmap-cell-size`,
`--heatmap-cell-gap`, `--color-ink`, `--color-paper`, `--color-on-ink-soft`,
`--color-ink-soft`, `--color-hairline`, `--color-focus`, `--font-mono`,
`--font-size-11`, `--font-size-12`, `--space-6`, `--z-menu` for the tip.

**Keyboard and screen reader.** `role="grid"` named by the title. The whole
grid is one tab stop: Left and Right move a week, Up and Down a day, Home and
End go to the start and the end, Escape hides the tip. Each cell's name says it
all: "412K output tokens on Thursday, December 17, 2026". The key is
`aria-hidden`.

**Breakpoints.** The calendar scrolls sideways inside its own box when it does
not fit, and starts at its newest end. An edge that hides more weeks fades out over
`--space-6` (a mask on the box, so it fits any ground); an edge with nothing behind it
does not. Every wide table fades in the same way (section 41). A focused day is scrolled
clear of the fade. At 800px and below the four figures sit
two by two. Cells never shrink.

---

## 31. Avatar and avatar upload

Reference: `profile.html` (Avatar), `account.html` (Photo upload) (`.av`,
`.upload`).

**Anatomy.** A square, never a circle: the person's photo, or the first letter
of the name on ink. A space (an organization or an enterprise) has its logo, or
its letter on paper with a hairline ink edge. That is how the two differ.

| Size | Token | Use |
|---|---|---|
| small | `--avatar-size` | beside a name in the top bar, a list, a meta line |
| medium | `--avatar-size-medium` | a member row, a space's card |
| large | `--avatar-size-large` | the side of a profile, the upload |

**Upload.** The large avatar as a preview; beside it a file button (section 38)
"Upload photo" or "Upload logo", and "Remove" when there is one. The picture is
cut to a square and made smaller in the browser; there is no crop tool.

**States.** Photo; letter (also while the photo loads, and when it fails: never
a broken image); a new picture shows in the preview at once and is saved with the
form; not an image ("Could not read the image" under the row, `role="alert"`, the old
picture stays); disabled.

**Tokens.** `--avatar-size`, `--avatar-size-medium`, `--avatar-size-large`,
`--color-ink`, `--color-paper`, `--border-width-hairline`, `--radius-none`,
`--font-weight-bold`, `--status-bad-text`.

**Keyboard and screen reader.** Next to a written name the avatar is
`aria-hidden`. Alone, it is an image named after the person. The file button
says what it changes.

**Breakpoints.** At 600px and below the large size drops to `--size-media`.

---

## 32. Repository switcher

Reference: `repository.html` (Repository switcher and the top bar's menus)
(`.crumb-btn`, `.menu`).

**Anatomy.** The repository's name in the breadcrumb is a button with a chevron.
It opens a panel under it (as the menus in section 9): a search field, then the
list. A row holds a lock (private) or a book (public), the name in bold, the
owner in `--color-ink-soft`, and a check on the repository you are in.

**States.**

- button: hairline `--color-on-slab-muted` edge; hover and open invert it;
- current row: the check, nothing else;
- marked row (where Enter would go): ink fill, paper text. Pointing at a row
  marks it;
- nothing found: "No matching repository" as a status line; the field stays.

The list is the one the app already holds, so the panel has no loading or error of
its own.

**Tokens.** `--color-on-slab`, `--color-slab`, `--color-on-slab-muted`,
`--color-paper`, `--color-ink`, `--color-ink-soft`, `--color-on-ink-soft`,
`--menu-min-width`, `--z-menu`, `--field-height`, `--button-height`,
`--size-icon`, `--size-icon-small`, `--font-size-13`.

**Keyboard and screen reader.** The button has `aria-haspopup="dialog"` and
`aria-expanded`. The panel is a dialog named "Switch repository"; focus goes to
the field and stays there. The field is a `combobox` with
`aria-activedescendant`; the list is a `listbox`. Up and Down move the mark,
Enter opens it, Escape closes the panel and gives focus back to the button.
The current row has `aria-selected="true"`.

**Breakpoints.** At 960px and below the owner is left out of the bar (still
read); the panel is as wide as the page less its margins. At 375px the list
scrolls inside the panel.

---

## 33. Sign-in card

Reference: `entry.html` (Sign in, Create an account) (`.entry`).

**Anatomy.** The *entry card*, shared by sections 33 to 35, by an invitation and
by joining an enterprise: a box `--entry-card-width` wide with a hairline ink
edge, alone on a quiet `--color-panel` ground. From the top: logo and wordmark,
a title, at most two lines of text, the fields, the full-width primary button,
then what else one can do.

- Two tabs choose Sign in or Create an account; they are a segmented control
  (section 12), the page's address does not change.
- "Continue with Google" and "Continue with GitHub" are large secondary buttons
  under the form, after the word "or". A server that has only one shows one.
- When the person was sent here, a line says why ("acme-labs/checkout-service is
  private or does not exist. Sign in if you were given access.").
- The logo row holds the logo and the wordmark alone, at the left. It is `--button-height`
  tall on every entry card, also while the card loads, so the title always stands at the
  same height.
- "Back" is a quiet button (section 6), the last thing in the sign-in card. It is there
  only when there is a page to go back to.

**States.** Default; a field with an error (section 8); the form refused
(a line in `--status-bad-text` above the button, `role="alert"`, the typed values
stay); sending ("Signing in&hellip;", `aria-busy`); the address must be verified
first ("Verification email sent", with "I verified my email" and "Resend
verification email"); the other provider failed (a note: the popup was blocked, too
many attempts, cancelled).

**Tokens.** `--entry-card-width`, `--card-padding-large`, `--color-panel`,
`--color-paper`, `--color-ink`, `--color-ink-soft`, `--color-hairline`,
`--field-height`, `--button-height-large`, `--button-height-touch`, `--font-size-18`,
`--line-height-18`, `--status-bad-text`, `--status-bad-bg`,
`--status-bad-edge`.

**Keyboard and screen reader.** A `<main>` with one `<h1>`, the title. The
fields are a `<form>`, so Enter sends it. `autocomplete` is set
("username", "current-password", "new-password"). On a refusal focus stays where
it was, and the note is announced.

**Breakpoints.** At 800px and below its large buttons are `--button-height-touch` tall.
At 600px and below the card takes the page's width with `--space-5` by `--space-4`
inside.

### The page a link in an account e-mail opens

Reference: `entry.html` (A link from an account e-mail). Four e-mails have such a link: confirm
your address, confirm another address, reset your password, and your address was changed
(section 58). All four lead to this page. It is the entry card and nothing else.

| State | Title | What it says | Buttons, the first is primary |
|---|---|---|---|
| checking the link | Checking the link from your email | the loading line of section 28 | none |
| a new password | Choose a new password | a form: the address, read only; New password with its hint and Show (section 39) | Change password; "Changing&hellip;" while it waits |
| the password is changed | Your password is changed | "You are signed in with the new one.", then what became of the other browsers and connections | My repositories, Account settings |
| changed, but not signed in | Your password is changed | "Sign in with the new one from now on." | Sign in |
| an address is confirmed | Your email address is verified | "You can now sign in as mina at example.com." | Sign in |
| a change of address is undone | Your email address is back | under which address one signs in again, and that the password should be changed too if somebody else asked for the change | Change the password, Sign in |
| the link is used up or too old | This link no longer works | that it has expired or was used already, and what to do in either case | for a password: Get a new link, Sign in; for an address: Sign in |
| a part of the address is missing | This link no longer works | "Click the link in the email again, or copy the whole of it." | as above, by what the link was for |
| the link could not be checked | as while checking | the error note with a way to try again (section 28) | none |

- *After a new password* two more lines say how far the change reaches. "Every other browser
  that was signed in to this account is signed out." stands there only when the server did it.
  When it did not, the line is "Other browsers may still be signed in. Sign them out in your
  account settings." Then, in `--color-ink-soft`: "cxt on your computers and the apps you
  connected stay connected. You can see and disconnect them in your account settings."
- *A link that is gone* does not say which of the two it is, expired or used, because the
  server does not know. It therefore answers both: sign in if it worked before, get a new
  link if not. Get a new link opens the card that asks for the address, with the address
  filled in when it is known.
- For someone who is signed in already, My repositories takes the place of Sign in.

**Keyboard and screen reader.** The address is in the form, read only, with
`autocomplete="username"`, so a password manager keeps the new password under it; the field
for the password has `new-password` and takes the focus. While the change is on its way the
button is not disabled: it keeps the focus and has `aria-busy`. When the card changes in
place, the focus goes to its new title, without a frame (section 1), so that the title is
read and nobody is left on a button that is gone.

---

## 34. Device approval

Reference: `entry.html` (Approve a device).

**Anatomy.** An entry card: "Approve CLI sign-in", the code on a
`--color-panel` block in mono (`--font-size-40`), a warning note ("Approve only
if it matches the code shown in your terminal."), Approve, who is signed in, and
"Not you? Sign out".

**States.** Waiting for the person; approving ("Approving&hellip;"); approved
("Return to your terminal", no button left); no code in the address (how to get
one, no button); expired or used (an error note, `role="alert"`, with what to run). Signed out: the
sign-in card comes first and returns here.

**Tokens.** As section 33, and `--color-panel`, `--font-mono`, `--font-size-40`,
`--line-height-40`, `--font-size-24`, `--line-height-24`, `--status-warn-text`,
`--status-warn-bg`, `--status-warn-edge`.

**Keyboard and screen reader.** The code is text, so it can be selected and read letter by
letter. The warning comes before the button in the reading
order. Nothing is focused by script: approving must be a choice.

**Breakpoints.** At 600px and below the code is set in `--font-size-24`.

---

## 35. MCP consent

Reference: `entry.html` (Let an agent read).

**Anatomy.** An entry card: a badge "Read only &middot; MCP", the question as the
title, who asks (bold), who is signed in, a `<dl>` with the permission, the
connection target and the return destination (both in mono), what the connection
can never do, a warning note, then Cancel and "Connect read-only" side by side.

**States.** Checking the request (one line, section 28); waiting; connecting (both buttons
hold, the primary says so); a request that cannot be used (error note and how to
start again, no buttons).

**Tokens.** As section 34.

**Keyboard and screen reader.** Cancel comes first. An address breaks anywhere
rather than being cut: the person must see all of it. The app's name comes from
the app that asks, and the note says it is not verified.

**Breakpoints.** The two buttons stay side by side at 375px.

---

## 36. Analytics consent banner

Reference: `entry.html` (Analytics choice) (`.consent`).

**Anatomy.** A band across the page, the last thing in it: a strong ink line on top,
a heading, what is collected in plain words, and two large buttons (section 6) in one
row. **Accept** is the primary button and comes first. **Decline** is the secondary
button right after it. Both are as wide as the wider of the two, `--space-3` apart, and
each answers in one press. Decline is never hidden, never a plain link and never
smaller. The band sticks to the bottom of the window
(`position: sticky`) but keeps its own room in the page, so the end of the page is
never behind it, and the page's `scroll-padding-bottom` is its height, so a focused
control is never hidden under it.

**Height.** The text is set by law and may be long. The band is at most half the window
high (`max-height: 50dvh`). The heading and the buttons always stay in sight; the text
takes the room that is left, never less than three lines, and scrolls when it needs
more. When half the window cannot hold the heading, three lines and the buttons (a very
low window, or a high zoom), the band does not stick: it stands at the end of the page
at its full height, and nothing in it scrolls.

**With a toast.** Both can be there at once. The toast then stands `--space-6` above the
top of the band, never over it (section 54).

**States.** First visit; opened again from the footer's "Analytics choice" (says
what is chosen now, and adds Close, a secondary button after the two, the same size);
the browser asks not to be tracked (says that nothing is stored and nothing is sent;
only Close, a secondary button). Nothing is stored until one is chosen.

**Tokens.** `--color-paper`, `--color-ink`, `--color-ink-soft`,
`--border-width-strong`, `--border-width-hairline`, `--layout-width-5`,
`--button-height-large`, `--button-height-touch`, `--button-padding-x-large`,
`--font-size-13`, `--line-height-13`, `--space-3`, `--space-5`, `--space-6`,
`--z-sticky`. Menus, the drawer, sheets and toasts are above it.

**Keyboard and screen reader.** A `<section>` labelled by its heading, last in
the page; it does not trap focus or block the page. Tab reaches Accept, then Decline.
While the text scrolls, and only then, it is a stop before them (`tabindex="0"`,
`role="group"`, named by the heading), so the arrow keys can move it; its focus ring is
inside. The reference has no script, so there it is always a stop.
On a first visit nothing in it takes focus by itself, so a stray Enter accepts
nothing. Opened from the footer, its
heading takes focus, and closing gives it back to the link.

**Breakpoints.** At 800px and below the row of buttons goes under the text, at the
left, in the same order: Accept, then Decline to its right, then Close if it is there.
They never stack, at 375px either. A hairline ink rule between the text and the buttons
shows where the text is cut.

---

## 37. Switch, checkbox and radio cards

Reference: `repository.html` (Controls in a form), `account.html` (`.switch-row`,
`.check`, `.choices`).

**Which one.** A *switch* acts at once and saves itself. A *checkbox* is part of
a form that has a Save. *Radio cards* choose one of two to four things that each
need a line of explanation; for more, or with no explanation, use a select.

**Anatomy.**

- Switch: label at the left, hint under it, at the right the word On or Off and
  the switch, `--switch-width` by `--switch-height`, square, its thumb
  `--switch-thumb-size`.
- Checkbox: a `--check-size` square, then the label, the hint under it.
- *Checkboxes as one question* ("What will you use it for?"): a `<fieldset>` that looks like a field
  (section 56). The legend stands where the label of a field stands, the hint under it ("Choose all that
  apply."), then the boxes in two columns, `--space-1` by `--space-4` apart, at 600px and below in one. One
  error for the whole group stands under the boxes: "Choose at least one." Where "Other" is a
  choice it is the last one, and ticking it shows a text field under the group with its own label
  ("What for?"). Unticking it hides the field and drops what was typed.
- *A consent* ("Send me advertising by e-mail (optional)") is a checkbox of its own, never part of a
  group or of another sentence. It is not ticked beforehand. Its label ends with "(optional)", and
  right under it stands in full what it means: who writes, about what, with which data, for how long,
  and that everything else works without it. It stands after the notice about the other data and
  before the button. Who agreed before sees it ticked and can take it back here. In the account settings
  the same consent is a switch with the same words, and a line under it says what was changed and on
  which day: "On January 7, 2027 you withdrew your consent to advertising by e-mail. Nothing more is sent."
- Radio cards: rows in one hairline ink box, each with a round mark, a bold
  title and a hint.

**States.**

| | Switch | Checkbox | Radio card |
|---|---|---|---|
| off | paper, ink thumb at the left | paper, hairline ink edge | ring only |
| on | ink fill, paper thumb at the right | ink fill, paper check | dot in the ring, bar at the left of the row |
| hover | the pointer only | the pointer only | the pointer only |
| focus | ring around word and switch | ring around the box | ring inside the row |
| disabled | `--color-ink-muted`, the hint says why | the same | the same; the choice made stays visible |
| error | goes back to what it was; a line under it in `--status-bad-text` | as a field | as a field |

A switch that is being saved keeps its new place and has `aria-busy="true"`.

**Tokens.** `--switch-width`, `--switch-height`, `--switch-thumb-size`,
`--check-size`, `--color-ink`, `--color-paper`, `--color-ink-soft`,
`--color-ink-muted`, `--color-focus`, `--radius-round`,
`--border-width-hairline`, `--border-width-edge`, `--duration-fast`,
`--easing-in-out`, `--layout-target-min`.

**Keyboard and screen reader.** The switch is a
`<button role="switch" aria-checked>` named by its label; Space and Enter change
it. Checkbox and radio are native inputs with a `<label>` around them, so the
whole row is the target; hints are tied with `aria-describedby`. A radio group
is a `<fieldset>` with a legend, and so are checkboxes that are one question. The hint and the error of
the group are the `aria-describedby` of the fieldset. When the form is refused, each of its boxes has
`aria-invalid="true"` and the focus goes to the first.

**Breakpoints.** The boxes of a question are in one column at 600px and below. The switch stays at the
right of its label at 375px.

---

## 38. File input

Reference: `account.html` (Photo upload), `repository.html` (Team defaults)
(`.file`).

**Anatomy.** A `<label>` drawn as a secondary button around a real
`<input type="file">` that fills it and cannot be seen. The words say what is
picked: "Upload photo", "Pick folder", "Replace". What is there now stands beside
it, with "Remove" or "Download".

**States.** As a button (section 6); chosen or sending: the words change;
refused: an error line under it and the old file stays; disabled. The browser's
own "No file chosen" is never shown. Dropping a file is an extra, never the only
way.

**Tokens.** As a button, and `--status-bad-text`.

**Keyboard and screen reader.** The input keeps focus and the ring shows on the
label (`:has(:focus-visible)`). Its name is its words, with the thing added when
there are several ("Replace .claude").

**Breakpoints.** None.

---

## 39. Password field

Reference: `entry.html` (Password field).

**Anatomy.** A text input (section 8) with a secondary button at its right:
the word Show, or Hide.

**States.** Hidden; shown (`type="text"`, "Hide", read as "Hide password"); too short (error
line, after the field was left, not while typing); a wrong password is an error
of the form, not of the field; a new password names its rule in the hint. A
secret that is already stored (a client secret, a header's value) shows an empty
field with the hint "Unchanged unless you type a new value".

**Tokens.** As section 8, and `--button-height`.

**Keyboard and screen reader.** The button has `aria-pressed` and
`aria-controls`; pressing it keeps the caret where it was. Pasting is never
blocked. `autocomplete` is "current-password" or "new-password", or "off" for a
secret that is not the person's.

**Breakpoints.** The button stays at the field's right at 375px.

---

## 40. Save bar

Reference: `repository.html` (Controls in a form), `account.html` (`.savebar`).

**Anatomy.** The last row of a settings form, under a hairline ink rule: at the
left how it stands, at the right Save.

**States.**

- nothing changed: "Saved" in `--color-ink-soft`, Save disabled;
- changed: "Unsaved changes" in bold ink, Save on;
- saving: "Saving&hellip;" on the button, `aria-busy="true"`;
- refused: the bar stays as changed, and a note with `--status-bad-*` comes
  under the form; an error of one field shows at that field too;
- leaving with changes, by a link, a tab, Back or Forward: a sheet asks (section 27),
  "Leave without saving? What you changed on this page is lost.", with "Leave without
  saving" and "Stay here". Several forms with changes ask once. Only closing or reloading
  the browser's tab shows the browser's own question, because no page may draw one there.

One form, one bar. A switch and the danger zone's actions apply at once and have
none; say so ("Each of these applies at once, without Save.").

**Tokens.** `--color-ink`, `--color-ink-soft`, `--border-width-hairline`,
`--space-3`, `--font-size-13`, and a primary button.

**Keyboard and screen reader.** The text is a `role="status"` region. Save is a
submit button, so Enter in a field saves. Focus stays on Save while it runs. After "Stay
here" it goes back to where it was.

**Breakpoints.** None: text and button stay on one row at 375px.

---

## 41. Data tables

Reference: `repository.html` (Members: Role capabilities), `organization.html`
(Provisioned identities) (`.tbl-box`, `.tbl`).

**Use one when** people compare values down a column. People, tokens, invitations
and audit records are *rows* (a list with a name, a meta line and its actions),
not tables.

**Anatomy.** Hairline ink rules above and below; column heads as mono section
labels over a hairline ink rule; hairline `--color-hairline` rules between rows;
no vertical rules, no stripes. Row heads are bold. Numbers are mono and
right-aligned, and a change has its sign written out. A state is a badge in its
cell, and what the person should do about it stands under the badge.

- Provisioned identities: user name, state, linked account, updated.
- Role capabilities: one row a capability, one column a role; a check or a minus,
  each with hidden words ("maintainer: Upload sessions allowed"). It stands on Members,
  where everyone who has a role can read it, not in the settings, which only owners open.
  At 800px and below it is a list (below).

**A table that is wider than its box** scrolls sideways inside it, and says that it goes on.
There is one sign, on the box, for every such table: the people an identity provider sent,
the storage of a space, the comparison of the plans, a table in Markdown.

- *The edge fades.* The table fades out over the last `--space-6` of the edge that hides more
  of it: at the right when it opens, at both sides on the way, at the left at the end. Its
  rules run through to the edge, so the fade is seen even where a column happens to end there.
  It is the mask of the heatmap (section 30) and fits any ground.
- *Words above the right end* say what a fade alone does not: "More columns →", at
  `--font-size-12` in `--color-ink-soft`, `--space-1` above the table. They are there as long
  as something is hidden at the right. At the end they go and leave their room, so the table
  does not move.
- Both depend on the table and its box, never on the width of the window. A table that fits
  has neither, and no room for them.
- They are a sign, not a control: nothing to press, nothing for a keyboard to stop at.
- Where the first column stays in sight, only the right edge fades: the names at the left are
  not to be blurred.

**A list that is longer than its room** (`guide.html`, `.list-more`, `data-fade="bottom"`, `"ends"` or
`"top"`) has the same sign, turned by a quarter. It is for a list that keeps its place beside a text
and scrolls by itself: the pages of a guide and its outline (sections 53 and 63).

- *The edge fades* over `--space-7`, at the end that hides more: at the bottom when it opens, at both
  on the way, at the top at the end.
- *A line under the list* says how many items are out of sight: "5 more below" and an arrow down. At
  the end of the list it says "8 more above" and an arrow up. It stands at `--font-size-12` in
  `--color-ink-soft`, in line with the items, with `--space-2` above and `--space-1` below. An item of
  which less than half shows counts as out of sight. The number follows while the list scrolls.
- *The line can be pressed*, and the list then goes on by its height less the two fades. It turns
  `--color-ink` and is underlined on hover. It is for the eye and the pointer only: no focus stop,
  and `aria-hidden`. With the keyboard the items themselves move the list, and while the focus is in the
  list its edges do not fade.
- A list that fits has neither. Where no list scrolls by itself, at 960px and below, there is no sign.
- A part of the app that fills a pane, such as the commit list or the side menu, does not get it: its
  scrollbar (section 57) says enough, and its end is the end of the window.

**States.** Loading and failed as in section 28 (the real head over rows of pieces; the
error note with "Try again"); nothing to show (no table at all: the text
above it stays); more than is shown ("Showing the first 3 of 41." under it). No sorting and no row selection: the server gives the order,
and the text above says which.

**Tokens.** `--table-cell-padding-x`, `--table-cell-padding-y`, `--color-ink`,
`--color-ink-soft`, `--color-ink-muted`, `--color-hairline`, `--font-mono`,
`--font-size-11`, `--font-size-12`, `--line-height-12`, `--font-size-13`,
`--line-height-13`, `--letter-spacing-label`, `--space-1`, `--space-2`, `--space-6`, `--space-7`,
`--layout-width-4` (the least width).

**Keyboard and screen reader.** A real `<table>` with a `<caption>` (it may be
visually hidden) and `<th scope>` on both axes. The box that scrolls is a
`role="region"` with a name and `tabindex="0"`, so the arrow keys scroll it. While it has
the focus its edges do not fade, or the ring would fade with them. The words "More columns →"
are `aria-hidden`: a screen reader reads the whole table anyway.

**Breakpoints.** A table keeps its least width and scrolls sideways in its box; its rows never
turn into cards. The one exception is *Role capabilities*. Each role adds one thing to the
role before it, so at 800px and below a list says the same in less room: "Every role also
includes what the roles above it can do.", then one line for each role, from viewer to owner,
with its name in bold and the one thing it adds. The table and the list are both in the page
and one is always `display: none`, so only one is read out.

---

## 42. Markdown

Reference: `session.html` (Markdown in an answer) (`.md`).

**Anatomy.** What an agent, a summary or a note writes, at reading size
(`--font-size-14`, `--line-height-14-read`), at most `--layout-measure` wide.

| Element | Look |
|---|---|
| paragraph, list item | reading text, `--space-3` between blocks |
| headings | the text's first level becomes `h4`: `--font-size-16`, then `--font-size-14`, then `--font-size-13`, all bold |
| small label (`.lbl`) | keeps its own `--font-size-11` and `--line-height-label`, also where it is a heading: "Recent requests" in a summary |
| list | square marks, or numbers; a nested list is indented by `--space-5` |
| inline code | mono, `--color-panel` ground |
| code block | mono `--font-size-12`, hairline `--color-hairline` edge, scrolls sideways |
| quote | a strong `--color-hairline` line at the left, `--color-ink-soft` |
| table | section 41, only as wide as it needs; its box scrolls, with the same sign, a name and a focus stop |
| link | an inline link (section 7), opens in a new tab |
| image | never loaded: its words and address as a link |

**States.** Long text is cut with "Show all" (section 20). Raw HTML shows as
text. A link that is not http or https shows as text.

**Tokens.** `--layout-measure`, `--font-size-16`, `--line-height-16`,
`--font-size-14`, `--line-height-14-read`, `--font-size-13`, `--font-size-12`,
`--line-height-12-read`, `--font-size-11`, `--line-height-label`, `--color-panel`,
`--color-hairline`, `--color-ink-soft`, `--space-1`, `--space-3`, `--space-5`.

**Keyboard and screen reader.** Headings start under the page's own, so the
outline stays whole. A code block or table that scrolls can take focus.

**Breakpoints.** None: only code and tables scroll.

---

## 43. Conversation parts

Reference: `session.html` (`.work`, `.call`, `.diff`, `.divide`, `.box`,
`.fold-btn`); the frame is section 19.

**Anatomy.** *What the conversation shows* is the segmented control of section 19, at
the right end of the heading Conversation. In the two short modes, what is left out is one *fold
button* in its place: a chevron and "Show the work before this answer (4 steps)"
or "Show this turn (9 events)", in mono.

| Part | Look |
|---|---|
| the agent's work | behind a strong ink line at the left |
| tool call | the tool's name in bold mono, what it was given in brackets |
| command | `$` and the command on its own line |
| result | its first line in `--color-ink-soft`; "The tool returned nothing." when empty |
| failed step | the badge "failed" (`--status-bad-*`) before the result |
| change to a file | a diff: removed lines on `--status-bad-bg` after −, added lines on `--status-ok-bg` after +, ink text; after 40 lines "&hellip; 52 more lines" |
| input | "View input", a fold button |
| reasoning | the label "reasoning", text in `--color-ink-soft` |
| compaction | a rule across with "Here the coding tool summarised the earlier conversation to free its context", then the summary in a box |
| summary cxt added | the same box with its own title |
| attachment | a dashed badge, "Attachment (not uploaded)" |
| interrupted turn | a dashed rule with "The person stopped the agent here" |
| notice | the label "notice" and its text, soft |
| recorded event | in Everything only: "Recorded event:" and its kind in mono |
| large message | a box with its size and a preview; opened, one part at a time with "Earlier part" and "Later part" and which bytes these are |
| commit | a rule across with sha and subject |
| not pushed yet | a dashed rule, "not pushed yet, so not shown" |
| where a link leads | the turn on `--color-mark-tint` with an ink edge at its left |
| before the first prompt, or a turn cut by the page | one soft line that counts the events |

**Between agents.** A box with a hairline ink edge: what it is in bold ("Asked a
sub-agent", "Report from a sub-agent", "Started a workflow", "Message from
another session"), who, the text, how it ended as a badge (completed, failed,
killed, stopped, pending), and a link to the other session. When that session is
not here, the edge is dashed and a line says why.

**States of the whole.** Loading; "Load more" at the end, which keeps focus and
adds under it; could not load (note, Retry, what is there stays); no conversation
uploaded; the session is archived; archiving asks first (what it does, what it
does not do, the command that removes it, then Archive and Cancel).

**Tokens.** `--status-ok-bg`, `--status-bad-bg`, `--status-bad-text`,
`--color-ink`, `--color-ink-soft`, `--color-hairline`, `--color-mark-tint`,
`--border-width-strong`, `--border-width-edge`, `--border-style-pending`,
`--agent-claude`, `--agent-codex`, `--font-mono`, `--font-size-12`,
`--line-height-12-read`, `--layout-width-5`, `--layout-measure`,
`--layout-target-min`, `--duration-fast`.

**Keyboard and screen reader.** A fold button has `aria-expanded`; what it opens
follows it. In a diff the marks + and − are read as "added" and "removed" from
hidden words, so color never carries it. A rule across is read as its words. A
turn that a link leads to takes focus once, by script.

**Breakpoints.** At 960px and below the segments and the calls between agents come
before the conversation. Diffs wrap; nothing scrolls the page sideways.

---

## 44. Collectors waiting

Reference: `views.html` (Waiting) (`.rows`, `.range`).

**Anatomy.** The Waiting view: a title with a count, a line that explains it, then

1. *Commits that wait*: subject, sha, branch, when it was pushed, when the wait
   ends; "and 3 more" after the first ten;
2. *Waiting for*: each computer with its owner, "short-lived" when it is one,
   last heard, when the wait ends, how many commits wait; at the right Rename
   (your own only) and Stop waiting;
3. *How long a push waits*: a *slider* with its value written at the right.

**Slider.** A native range input, drawn here and not by the browser: a strong ink line, and on
it a square of `--size-icon`. It is `--size-control` tall, so that a finger finds it. Label
above, value in mono, hint under it. Disabled, line and square are `--color-ink-muted`; in high
contrast mode both are `ButtonText`.

**States.**

- renaming: the row opens a field, a hint, Save, Remove name and Cancel; a
  refusal shows under the field;
- slider: saved when the person stops ("Saving&hellip;", then nothing); failed
  (`--status-bad-text`, back to what it was); read only for people who may not
  change it, with the reason;
- nothing waits: one line, "Nothing is waiting; a push without a session waits up
  to 3 days&hellip;", with "Change" that opens the slider;
- alerts above the lists: your own cxt failed (what it reported, what to run),
  GitHub is not connected (Connect GitHub, or whom to ask), could not read.

**Tokens.** `--color-ink`, `--color-ink-soft`, `--color-hairline`,
`--color-ink-muted`, `--status-warn-*`, `--status-bad-text`, `--font-mono`,
`--font-size-12`, `--font-size-13`, `--border-width-strong`, `--size-icon`,
`--size-control`, `--layout-width-4`, `--field-height`.

**Keyboard and screen reader.** Lists under headings. The slider's
`aria-valuetext` is "3 days"; arrows move a day, Home and End go to the ends.
Renaming moves focus to the field and back to Rename. Rename and Stop waiting
name their computer.

**Breakpoints.** At 600px and below a row's buttons go under its text.

---

## 45. Upload tokens

Reference: `account.html` (Upload tokens). The same rows serve CLI tokens,
signed-in browsers and MCP applications; SCIM tokens, signing keys and recovery
codes use the same *shown once* box (`organization.html`).

**Anatomy.** One line on what it is for; a name field with "Make token"; the
tokens as rows: name and its last four characters in mono, when it was made and
last used, Revoke.

**Shown once.** A box: a warning note "Copy it now", the token in a command block
with Copy, numbered steps on where to put it (a `<dl>` of host, header, prefix
and value; a repository select; the line to run), and Done.

**States.** None yet ("No upload tokens."); making; just made; could not be made
(note, the name stays typed); Revoke asks first in place (section 27), naming the token
and what stops; the row then goes. After Done, or a reload, the token cannot be shown
again.

**Tokens.** `--status-warn-text`, `--status-warn-bg`, `--status-warn-edge`,
`--color-ink`, `--color-ink-soft`, `--color-hairline`, `--font-mono`,
`--font-size-12`, `--card-padding`, `--field-height`, `--button-height-small`.

**Keyboard and screen reader.** After making, focus goes to the box's heading; the
note is `role="status"`. Copy says what it copies. After Done, focus goes back to
the name field; after Revoke, to the next row.

**Breakpoints.** At 600px and below Revoke goes under the row's text; the token
wraps, it is never cut.

---

## 46. Notification history

Reference: `repository.html` (Settings: Notification delivery), `account.html`
(Notification delivery: every state). It is a section of its own in a repository's
settings (section 52).

**Anatomy.** Newest first, one row a delivery: a status badge and what happened;
then when, the number of attempts and the HTTP code; then the reason and the next
attempt when there are any; at the right "Retry with current webhook" when it
needs attention.

**States.**

| State | Badge |
|---|---|
| Queued | plain |
| Sending | `--status-info-*` |
| Retry scheduled | `--status-warn-*` |
| Delivered | `--status-ok-*` |
| Needs attention | `--status-bad-*` |

None yet ("No notifications queued yet."); could not load; the retry could not be queued (both
`role="alert"`).

**Tokens.** The four status sets, `--color-hairline`, `--color-ink-soft`,
`--font-size-12`, `--font-size-13`, `--button-height-small`.

**Keyboard and screen reader.** Each delivery is an `<article>` named by its state
and what happened. A state that changes while the page is open is not announced
row by row.

**Breakpoints.** At 600px and below Retry goes under the text.

---

## 47. GitHub connections and repository picker

Reference: `account.html` (GitHub connections).

**Anatomy.** A page in the account area.

1. What came back from GitHub, as a note (verified, saved, waiting for approval,
   failed and why).
2. *GitHub identity*: one line and "Verify GitHub account".
3. One section for each owner, you first: `/slug`, a status badge, and Connect,
   or Check again and Disconnect. In it:
   - the pairs, "alex/checkout-service → acme-labs/checkout-service", each with
     Remove link;
   - *Ready to pair*: matches found, each with Pair;
   - *Not readable on GitHub yet*: a dashed box with "Add on GitHub ↗";
   - the pairing form: the picker, a select with the CXTHub repository, Save
     connection;
   - teams, with a checkbox to synchronize their members.
4. How to pair, as numbered steps with command blocks.

**Picker.** A menu of the repositories GitHub lets the App read: a mark and the
name in mono, a check on the chosen one, and after a rule "Add repository&hellip;",
which goes to GitHub.

**States.** Badges: Connected (ok), Checking connection (info), Retry scheduled
and Team access needs attention (warn), GitHub access unavailable (bad), Not
connected and Disconnected (plain). While it checks, a line says the lists come
back; the page looks again on its own. Nothing to pair: say what to do. Not set up
on this server: one neutral note, no buttons. The other tab, after GitHub saved: an
entry card that says it can be closed.

*Disconnect and Remove link ask first*, in a sheet whose safe answer is "Keep it connected"
(section 27). Remove link asks "Remove the link between {github} on GitHub and {own} on CXTHub?".
Both sides often have the same name, so the sentence also says where each one is. A long name wraps.
The body says what ends:

| The link of | The body |
|---|---|
| a repository | "Sessions stop appearing under new commits until you connect the repository again." |
| a team whose members are synchronized | "People who are in the CXTHub team only through GitHub leave it at once, and lose the access it gives them." |
| a team without that | "The people in the CXTHub team stay in it." |

Disconnect says "Until you connect again, sessions stop appearing under new commits of the
repositories linked here." It speaks of team memberships only for an organization.

**Tokens.** The status sets, `--color-ink`, `--color-ink-soft`,
`--color-hairline`, `--border-style-pending`, `--menu-min-width`, `--z-menu`,
`--font-mono`, `--card-padding`, `--entry-card-width`.

**Keyboard and screen reader.** The picker is a menu button: `role="menu"` with
`menuitemradio` and `aria-checked`; arrows move, typing jumps, Enter chooses,
Escape closes and returns focus. The arrow in a pair is read as "paired with".

**Breakpoints.** At 600px and below a pair's button goes under it; long names
break.

---

## 48. Organization, team and enterprise screens

Reference: `organization.html`.

**Anatomy.** The *profile layout* (also `profile.html`): a side column
`--layout-menu-width` wide with the large avatar, the name as the `<h1>`, the
address in mono, a badge (Organization, Enterprise) and your role; at its right
the tabs on paper (section 11) and the tab's content. The account area is the
same with a list of pages in the side column.

*A person's profile* has no tabs. In this order: what waits for your answer (repository
transfer requests, then the invitation inbox, section 49), Repositories, Token activity
(section 30). The first two are there only on your own profile and only while there is
something in them. Other people see the repositories they can open, then the activity.

**Tabs.**

| Tab | Content |
|---|---|
| Repositories | cards: name, visibility badge, address in mono, description, meta line |
| Teams | rows, then one team: its people, its repositories, add and remove |
| People | rows: avatar, name, role select, Remove; then invitations (section 49) |
| Policies | one form: selects and checkboxes with a save bar |
| Audit log | rows: what happened in bold, who and what, the time in mono at the right; Load older records, Export |
| Storage usage | a badge, four figures, a table (section 41) |
| Settings | logo, name, description, address; Plan, which leads to Billing (section 26); at the end delete |
| Enterprise: Organizations | rows with people, repositories and storage; join requests; ask one by its address |
| Enterprise: Identity | one form each: OpenID Connect, SAML, approvals of CLI and MCP, Require SSO, recovery code |
| Enterprise: Settings | Plan, which leads to Billing (section 26); one form each: name and address, verified domains, audit log delivery, retention period and legal holds, IP allowlist, SCIM, access by groups; at the end delete |

**Leaving an organization** asks first (section 27): "Leave Acme Labs?", then what ends at once and
what stays, "Leave organization" and "Stay in the organization". The e-mail to a person whom a
GitHub team added links to the same question; it opens over the list of the reader's organizations.
*When a link has nothing to ask any more*, the page does not stay silent: an info note over the
list (section 21, `role="status"`) says why. "You have already left Acme Labs." to somebody who
left, and to anybody else that the account they are signed in with is not a member, and that the
e-mail may have gone to another account of theirs.

**Who stayed behind** (access by groups, `organization.html`). Somebody whose role was changed by
hand keeps the access after leaving the group that brought it. Such people have a list of their own
with their number in its heading. A row says who it is, which role in which organization or team, and
which group was left and when. It has two buttons: Keep, which settles it for good, and Remove, which
asks in the row, with "Decide later" as the safe answer (section 27). Who may not decide sees the row
without buttons.

**The form of an identity or a policy** always has the same order: how it stands
now (a badge and a line), what to copy out (read-only fields), what to fill in,
one primary button, then the others. What is missing first is a note above the
form ("Before turning Require SSO on, an owner must save a recovery code"), and
the button stays disabled.

**States.**

- *Removing a person* opens in their row: what happens to their access as a
  select that starts empty, a hint, Remove (disabled until chosen) and "Keep the member".
- *The last owner*: the select and Remove are off, and a line says why.
- *Deleting a space* or a repository: the row says "Once deleted, nobody can see it. It is
  kept for at least three months and can be restored.", and its button, Delete, opens a sheet.
  The sheet says what is kept, until when, and who can delete it for good after that: whoever
  could delete it. It says what becomes of a paid plan: its payments stop at once, without a
  refund, and it goes on when it is restored within the period already paid for. It lists what goes
  with it, five names at most ("and 3 more"). Its buttons are "I agree" and "Keep it"; "Keep it"
  is the primary one and has the focus. No name is typed, because this can be undone. Afterwards the
  app opens Deleted, below, with a note over its list: "acme-labs is deleted. You can restore it
  here."
- *A change that could lock you out* needs its own checkbox that says so.
- *Disabling an identity connection*: the question has a line under its title with the kind (OpenID
  Connect or SAML) and the issuer, because both can stand on one page with the same button.
- Emergency access: a warning note over the whole page for as long as it lasts.
- Empty tabs: one line each. No access: the tab is not there.
- Creating: one column; an address that is taken is an error at its field.

**Tokens.** `--layout-menu-width`, `--avatar-size-large`,
`--avatar-size-medium`, `--card-padding`, `--color-ink`, `--color-ink-soft`,
`--color-hairline`, `--status-*`, `--font-size-24`, `--font-size-13`,
`--border-width-bar`, `--field-height`, `--button-height-small`,
`--button-height-large`, `--avatar-size`, `--size-icon-small`, `--space-2`, `--space-3`,
`--layout-width-4`.

**Keyboard and screen reader.** The side is an `<aside>` named after the space.
The tabs are links in a `<nav>`. A row's select and Remove name the person. After
removing, focus goes to the next row's name.

**Breakpoints.** At 600px and below a row's controls go under its name. At 960px and below the
side comes above the content, and is kept short there, so that the content begins on the first
screen of a phone:

- *The head of a person, an organization or an enterprise* is whole on the first tab only:
  avatar, name, address, badge, role and description. On every other tab it is one line: the
  small avatar (`--avatar-size`), the name, still the `<h1>`, and at the right the person's
  role as a badge, `--space-3` apart. A long name wraps. The tabs follow `--space-2` below it.
- *A list of pages* beside the content, as in the account area, is there only beside it: at
  960px and below there is no list and nothing in its place. The account menu (section 9) leads
  to the same pages in the same order and marks the one that is open.

### Deleted: what can still be restored

Reference: `deletions.html`. The last page of the account area, and where the e-mails about a
deletion lead (section 58). It lists the repositories, organizations and enterprises that the
reader could have deleted and that are still kept.

**Anatomy.** The title, one line on what the page is for, then rows (`.rows` with
`.rows-top`). In a row, from the top:

1. the name, a heading;
2. what it is and when it was deleted, for a repository also whether it counts toward storage;
3. *one* reason why something cannot be done now, the one that lasts longest;
4. the day it is deleted for good if nobody decides; not under a legal hold, and not when it
   cannot be restored now;
5. with a paid plan, until when it comes back: "Its paid plan comes back if it is restored before
   Jan 2, 2027, 4:43 PM.", with day and time. One plan of something inside it is named: "The paid
   plan of harbor-docs/site comes back if it is restored before Jan 9, 2027, 11:05 AM." Several
   plans are counted, its own and those inside it, and the day is the first on which one of them
   ends. Not where the access policy refuses;
6. where it is so: that only its content comes back, and that an e-mail was refused;
7. two folds (section 20), closed: what comes back with it, and who gets access back.

At the right **Restore** (primary) and **Delete for good** (secondary), and under a legal hold,
for those who may, **Release the legal hold**. The buttons stand at the top of the row, so they
do not move when a fold opens.

| It is so | The reason | Restore | Delete for good |
|---|---|---|---|
| less than three months ago | Can be deleted for good from, with day and time | on | off |
| more than three months ago | none | on | on |
| the reader may restore it, but not delete it for good | You cannot delete it for good, but you can restore it. | on | off |
| a legal hold | Kept by a legal hold, and that it can still be restored | on | off |
| what it belongs to is deleted too | Restore that first. | off | off |
| the enterprise's access policy refuses | says so, and that it is this sign-in or this network | off | off |
| already being deleted for good | Being deleted for good. It cannot be restored. | not there | not there |

**The sheets** (section 27).

- *Restore* brings something back, so its button is the primary one and Cancel the secondary.
  Everybody who had access is ticked; who should not get it back is unticked (`.choices`,
  section 37). An organization or enterprise needs an owner: without one the button is off and a
  line says "At least one owner has to come back." A name that somebody took meanwhile has a field
  for a new one, first in the sheet. Then what becomes of its paid plans, below. Last, small, what
  does not come back: invitations, join requests, SCIM tokens.
- *Delete for good* takes something away: the name is typed, the first button is a line button,
  and the primary one says "Keep it".
- *Release the legal hold* asks the same way, without typing: "Keep the legal hold".
- While one runs, everything in it is off, the button says so ("Restoring&hellip;"), and the sheet
  does not close.

*Paid plans in the restore sheet.* One line for each plan that comes back, with the day its period
ends. It begins "Its plan goes on: Basic until Jan 2, 2027", or, for a plan of something inside it,
"The plan of harbor-web/shop goes on: ...". What follows says whether anybody is charged:

| It is so | What follows |
|---|---|
| the payments go on | , then it renews automatically by PayPal. |
| they were cancelled before, or another plan covers it | . It is not renewed automatically. |
| who pays is unticked in this sheet | . It is not renewed, because mina pays for it and does not get access back. |
| who pays has no access any more | . It is not renewed, because the person who pays no longer has access. |
| a plan without an end | only "Its plan goes on: Enterprise." |

Under the person who pays, as a second line of the hint: "Pays for the plan. Without this person it
is not renewed." Where only something inside it has a plan, a small line follows: "Everything else
comes back without a paid plan." Where nothing has one: "It comes back without a paid plan, and
nothing is charged. Above the Free limits it stays readable but takes no new uploads."

**States.** Loading: rows in this shape, eight (section 28). Nothing there: "Nothing is
deleted." Could not load: a note with "Try again". Done: a note over the list, ok, or warn when
something did not come back that nobody left out. Just deleted: the app opens this page, and an
ok note says "{name} is deleted. You can restore it here." It is there at once, also while the
rows are still read. An error stands where the action was: in the sheet over its buttons, at the
field, or in the row. When several names are taken and a new one is refused, nobody can say
which, so one line stands over the buttons and no field is marked.

**Tokens.** Those of the rows, the sheet and the notes; `--layout-target-min` for the words of
a fold.

**Keyboard and screen reader.** The buttons of a row name the thing ("Restore harbor-tools"). A
button that is off points to its reason with `aria-describedby`. When a deletion opens the page,
the focus goes to the note over the list (`tabindex="-1"`), and no frame is drawn there (section
1). After Restore the row is gone with its button, so the focus goes to that note, too; so it does
after Delete for good, which leaves the row without buttons. The lines about paid plans are a live
region (`aria-live="polite"`), because they change with the people who are unticked.
After the hold is released its button is
gone, and the focus goes to Restore in the same row. After Cancel it goes back to the button.

**Breakpoints.** At 600px and below the buttons go under the row's text, and wrap.

---

## 49. Invitations and setting-change requests

Reference: `organization.html` (Invitations, Ask for a change),
`entry.html` (Invitation), `profile.html` (Invitation inbox),
`repository.html` (Invites).

**Anatomy.** Three parts: creating, the rows, and answering.

*Creating one.* To an organization or an enterprise: "Email or @username", a role
and Create invitation. To a repository: a role, an expiry and an optional address;
the link then shows in a command block.

*Rows.* Who, a badge (Pending info, Accepted ok, Cancelled plain, Expired warn),
then role, date and what became of the email in words ("Email sent", "Email could
not be sent. Copy the link instead."). A pending one has Copy link, Renew and
resend, Cancel; an expired one only Renew. Cancel asks first, and so does Revoke on a
repository's invite link (section 27); the safe answers are "Keep the invitation" and
"Keep the link". The line under the title of the second has the link's role and until when it works;
for a link that has expired it says "expired" instead of a date to come.

*Answering.* The inbox on your profile has Accept (primary) and Decline in the
row. The link opens an entry card with the same two.

*Asking for a change.* A member who may not change a setting sees, in its place,
one line and a form: the setting, the value they want, a message with the number
of characters left. The request's link opens an entry card: who asked for what, when, the
message as a quote, "Open the settings".

**States.**

- Creating: sending ("Sending&hellip;"); refused ("No account has this username." at
  the field); the link copied (the button says so).
- An invitation's card: pending; for another account (says which one, offers to
  switch); accepted ("Open space"); no longer open; not found.
- A repository's link joins at once and ends in the repository, with a toast. When the
  link has expired, was withdrawn or does not exist there is no repository to end in, so
  it is an entry card: "Join a repository", an error note with the reason and whom to
  ask, what the server said in a fold, and "My repositories" as the way on.
- A request: sending; sent (`role="status"`, the form goes); refused, with the
  reason; its link when the request is no longer there.

**Tokens.** The status sets, `--color-hairline`, `--color-ink-soft`,
`--entry-card-width`, `--card-padding-large`, `--field-height`,
`--button-height-small`, `--border-width-strong` (the quote).

**Keyboard and screen reader.** Row buttons name the person. "Link copied" is
announced through `role="status"`. The characters left are tied to the field and
announced only near the end.

**Breakpoints.** As sections 33 and 48.

---

## 50. Drop-down

Reference: `dropdown.html` (`.sel-s` on paper, `.sel-slab` on the slab).

**Anatomy.** A select (section 9) outside a form: one choice from a list, in a row or a
bar. As wide as its longest choice, a chevron `--size-icon-small` wide, `--space-3` from
the right. It has two looks:

- *On paper*: `--button-height` tall, a hairline ink edge, paper ground, ink text. It
  picks a role in a list of people and how long an invite link lasts (sections 48 and 52).
- *On the slab*, in the menu button's look: `--size-control` tall, a hairline
  `--color-on-slab-muted` edge, `--color-slab` ground, the chosen words and the chevron in
  `--color-on-slab`. No page has it now.

Both are the native select. The open list is the platform's own, `--color-ink` on
`--color-paper` in both looks.

*When.* Two to five short choices that fit in one row are a segmented control
(section 12). A list that does things or leads somewhere is a menu button (section 9).
The language is not a choice (section 1).

**States.**

| State | On paper | On the slab |
|---|---|---|
| hover | no change | inverted: `--color-on-slab` ground, `--color-slab` words and chevron |
| focus | ring in `--color-focus`, at `--focus-offset` | the same ring in `--color-focus-on-slab` |
| open | no change | inverted while the list is open |
| disabled | edge, words and chevron in `--color-ink-muted` | not drawn: leave it out |

Choosing takes effect at once, with no Save.

**Tokens.** `--button-height`, `--color-ink`, `--color-ink-muted`, `--color-paper`,
`--color-focus`; on the slab `--size-control`, `--color-slab`, `--color-on-slab`,
`--color-on-slab-muted`, `--color-focus-on-slab`; both `--size-icon-small`, `--space-3`,
`--space-7`, `--font-size-13`, `--line-height-13`, `--letter-spacing-ui`,
`--border-width-hairline`, `--focus-width`, `--focus-offset`.

**Keyboard and screen reader.** Native, as section 9. It has a label in view beside it or
an `aria-label` that names the choice, and is read as "Time span, Last 30 days". The
chevron is `aria-hidden`.

**Breakpoints.** None: it keeps its words at every width. A choice whose words do not fit
in the bar on a phone does not belong in the bar.

---

## 51. Not found and app errors

Reference: `notfound.html`.

**Anatomy.** The app's bar, then on paper:

- *Not found*: "404" in the display size, "Page not found." as the title, one
  sentence that says what to check, then Repositories and Home.
- *App error*, what the boundary shows when a screen breaks: the bar stays; in place
  of the screen "Something went wrong.", one sentence, and "Reload the page"
  (primary).
- *One thing is missing* keeps the page's frame: the same block without the number.
  A private repository or one that is not there (one text for both, so it never says
  which), no access to one part, no person or organization at this address.

**States.** The texts above are the states. A request the server refused is not a
page: it is a note with the sentence for it (section 21).

**Tokens.** `--font-size-72`, `--line-height-72`, `--letter-spacing-display`,
`--font-size-43`, `--line-height-43`, `--letter-spacing-display-small`,
`--color-ink-soft`, `--layout-measure`, `--space-9`, `--button-height-large`.

**Keyboard and screen reader.** The title is the `<h1>`; "404" stands above it
as text. The browser tab says "Page not found". The app error is `role="alert"` and
takes focus.

**Breakpoints.** At 800px and below the number is set in `--font-size-43`.

---

## 52. Repository screens: public browse, dashboard, settings, create

Reference: `repository.html`, `app.html`, `profile.html` (repository cards).

**Anatomy.** The parts are the dashboard, a visitor's view, the settings, creating a
repository, and the card in a list.

*Dashboard.* The app screen: bar, tabs (Sessions, Code repositories 1, Members 4,
Settings), content.

- *Code repositories*: rows with the address in mono, then "Setup address:" with its
  address, and at the right Copy, Open code repository and Sessions. None yet: the one
  command that sets it up, in a command block.
- *Members*: rows with a role select and Remove; the primary owner has words in
  place of controls. Beside them the invite links. Last what each role may do, as a table or,
  at 800px and below, as a list (section 41).
- *Repository details*, opened from the side menu and shown like the views in
  section 55, so the commit list and the open commit keep their room: About with description, website and topics, and Edit; Team defaults with one row
  a folder, Download and Replace; Secrets with a badge "end-to-end encrypted", the
  values, a passphrase, Encrypt and save.
- A storage note over the tabs when the space is near or at its limit.

*A visitor's view* of a public repository is the same screen, read only: the
badge "Public" in the bar, Sign in in place of the menus
(section 3), only the Sessions tab, a side menu without On Hold, Worktrees and the setup
address, sessions as far as they are pushed. Someone signed in who is not a member keeps
their menus, and the badge says "Public view". Private or not there: one title, one
sentence, "Sign in with another account".

*Settings.* Links to the sections under the title (section 56), then the sections with the
name at the left and the form at the right, in this order: first what is set, then what only
reports, last the danger zone.

| Section | Holds |
|---|---|
| Visibility | radio cards, the role of non-members, a switch for GitHub sync, a save bar |
| GitHub | which GitHub repository it is paired with and through whom; when it is not, a note and the way to connect (section 47) |
| Permissions | a select, the webhook, how long replaced reports are kept, a save bar |
| Team passphrase | whether it is set, its key, who changed it last, the command that changes it |
| Notification delivery | section 46 |
| Storage | a meter and what the space holds together |
| Danger zone | rows with a name, what it does and a secondary button; nothing in it is red; each asks first, in place or in a sheet |

Archived: a neutral note over the page, and the forms are read only.

*Creating.* Its own page, one column: owner select (you, or an organization),
name with its rule, the line that new repositories are private, Create and
Cancel.

*Cards* (`profile.html`): a hairline ink edge, `--card-padding`, name in bold,
visibility badge, address in mono, description, meta. The whole card is one link;
hover underlines the name.

**States.** Storage loading (a line and an empty track, section 28), could not load, not measured, near the limit, full;
archived; visibility locked by GitHub sync; nothing connected yet; no invites;
creating at the old address of a moved repository (a note and a button that takes it
over), a name that is taken (an error at the field), or where you may not create one
(a note, Create off); a list with no repository (the steps to the first one), and one
that could not be read.

**Tokens.** `--card-padding`, `--color-ink`, `--color-ink-soft`,
`--color-hairline`, `--color-on-slab`, `--color-on-slab-muted`, `--status-*`,
`--meter-height`, `--font-mono`, `--font-size-13`, `--layout-menu-width`,
`--layout-width-4`, `--field-height`.

**Keyboard and screen reader.** Each settings section is labelled by its heading.
Repository details
is a view with its own `<h1>`. A card's link is its name; the rest is read after it.

**Breakpoints.** At 960px and below a settings section stacks its name over its
form. At 600px and below row
actions go under their text.

---

## 53. Legal and long documents

Reference: `legal.html` (`.doc`, `.toc`); for a guide and its articles, `guide.html` (`.doc-*`).

**Anatomy.** At the left, on this page: the articles as links. At the right, at
most `--layout-measure` wide: the title in the display size
(`--font-size-43`), the date it takes effect, a lead paragraph, a note on which
version governs, the operator as a `<dl>` in a box, then the articles: a heading,
paragraphs, square-marked lists. `--space-7` between articles.

*The version that governs.* The Korean version of these documents is the original, so
everyone must be able to open it, whatever their browser's language. Every document that
has a Korean original begins with a note, and the note ends with a plain text link:

| Shown | The note says | Its link |
|---|---|---|
| in English | "This English version is a translation. The Korean version is the original and governs if the two differ." | "Read the Korean original" |
| in Korean, by the link or because the browser is Korean | in Korean, that this is the original and governs | "Read the English translation", in English and with `lang="en"`, because it is there for someone who reads English |

- The link opens the same document in the other language, at an address of its own that
  names the language, so a reload or a link sent to someone shows the same version.
- It changes nothing else: every other page still follows the browser (section 1), and
  nothing is remembered.
- The page's `lang` is that of the version shown; the link says where it leads with
  `hreflang`.

**States.** The article a link leads to is not marked, only scrolled to. A
document that is not set up on this server is the not-found page.

**Tokens.** `--layout-measure`, `--layout-menu-width`, `--font-size-43`,
`--line-height-43`, `--letter-spacing-display-small`, `--font-size-18`,
`--font-size-16`, `--line-height-16`, `--font-size-14`, `--line-height-14-read`,
`--space-2`, `--space-3`, `--space-7`, `--status-info-text`, `--status-info-bg`,
`--status-info-edge`.

**Keyboard and screen reader.** The list is a `<nav>` named "On this page"; every
article is a `<section>` labelled by its heading, with an `id` that does not
change.

**Breakpoints.** At 960px and below the list comes before the text. Printed, the
bar, the list and the footer are left out.

### A guide and its articles

Reference: `guide.html`. It is one page of the guide, with both lists working.

**Many pages, not one.** Each part of a guide is a page with an address of its own
(`/guide/<name>`), and `/guide` is the overview. Articles ("More guides") are pages of the same
layout. A page has a title, a lead paragraph and sections: text, sub-headings of two levels, lists,
tables (section 41), info notes, numbered steps with commands (section 22) and the three parts
below. It has no date and no note on a version, since both languages say the same. An article that
is in English only is marked with `lang="en"`, and so is its name in every list. A prompt for an
agent is a command block, and under it a line in `--color-ink-soft` says what the agent does then.
A command of several lines is one box with one Copy, never one box for each line.

*The two lists* stand at the left, one under the other, in a column at most `--layout-menu-width`
wide. Both stay in sight while the text scrolls.

1. *All pages* (`.doc-list`). Under the mono label "Guide for teams" the overview and the pages in
   their order, under the label "More guides" the articles. The items are those of the side menu
   (section 4), so the open page is marked in the same way. The open page is brought to the middle
   of its list when it would be hidden, until the reader scrolls or moves in the list.
2. *On this page* (`.doc-outline`), `--space-6` below, under a hairline ink rule: the outline
   (section 63). A page without headings has none, and no rule.

The outline takes at most half the height, and the list of pages takes what is left. Either one, when
it is longer than its room, scrolls by itself with the sign of section 41.

*Where the text stands.* It is at most `--layout-measure` wide and stands in the middle of the
window, not of the room beside the lists: the columns at its left and at its right are equally wide.
Where the window is too narrow for that, the text stands right beside the lists, `--space-7` from
them.

*Previous and Next* (`.doc-turn`) stand at the end of a page of the guide, under a hairline ink rule
with `--space-5` above and below it: the word in `--color-ink-soft` at `--font-size-12`, under it
the name of that page in bold. Next stands at the right end, also when it is alone. The first and the
last page have one of the two. The overview and the articles are in no order and have neither.

*The overview* lists every page with its name as a bold link and one line on what it answers,
between hairline rules, then "More guides" in the same way.

**A screen of the app** (`.doc-shot`) shows the part of a screen that the text speaks about. It is
drawn as text in HTML, never as a picture.

- The box (`.doc-figure`) has a hairline edge in `--color-ink`. It has no shadow and no frame of a
  browser or a phone. Parts are separated by hairline ink rules, with `--space-5` by `--space-6`
  inside, at 600px and below `--space-4`.
- Its words come from the app's own texts and its look from the app's own styles, so it changes
  together with the app. Nothing is copied by hand. Nothing in it is a file. People and what they say are
  invented.
- One drawing serves both languages, light and dark, and every width. It wraps on a phone like the
  app itself.
- It is cut to the part that is explained: a head, a list of three rows, a form. Never a whole
  window, and never the bar with its menus.
- Nothing in it can be pressed: no focus stop, no pointer, nothing on hover. What is a button or a
  link in the app is a `<span>` with the same look. Its text can be selected, as all text.
- Headings in it are paragraphs with the look of a heading, so they do not come into the outline of
  the page.

*Numbers* (`.doc-point`) tie a drawing to its words. A number is bold, `--font-size-14`, in
`--color-on-mark` on `--color-mark`, at least `--space-5` wide, without an edge. It stands *in the
line*, `--space-2` before or after the words it belongs to, and wraps with them. So it covers
nothing at any size and in any language. Under the drawing, `--space-3` below, an ordered list says
what each number means, one sentence each, in the reading order of the drawing. In a list of
commits, where the newest is at the top, the numbers may follow time instead: 1 is the lowest
commit, and the list tells what happened from there up. A drawing has one order, never both. Four
are enough; a drawing that needs more is two drawings. No number is without its sentence, and a
drawing that its text explains already has none.

*What a terminal shows* (`.doc-screen`) can be selected, is read
aloud and wraps on a phone. A box with a hairline ink edge on the page's own ground, without the
colored buttons of a window. At the top, over a line, the program in bold at `--font-size-13`:
"Terminal", "Claude Code", "Codex". Then mono at `--font-size-12`.

| Line | Look |
|---|---|
| typed by the reader, after `$` or the agent's own prompt sign | bold |
| the chosen line of a menu, after the same sign ("&rsaquo; 1. Review hooks") | as it is: it is printed, not typed |
| printed | as it is |
| left out here, after three raised dots: "more lines: the hooks, the CXTHub tools" | `--color-ink-soft`; it says what is missing |
| longer than the box | goes on two characters further in |

What it shows is real output, only shorter. It has no Copy: what the reader is to type stands in a
command block before it. A page that shows a screen or a terminal ends with one line that says what
is real: "The commands and what they print are real. The screens of the app are drawn here as text, in the words
the app uses. The people, the shop and what the agents say were made up for this guide."

**States.** The open page in the list, the heading that is being read (section 63), a list that is
longer than its room (section 41). After a page is chosen with the keyboard the focus stays on that
page's item in the list, so that the next one is one step away.

**Tokens.** As above, and `--color-mark`, `--color-on-mark`, `--color-ink`,
`--color-ink-soft`, `--border-width-hairline`, `--font-mono`, `--font-size-13`, `--line-height-13`,
`--font-size-12`, `--line-height-12`, `--line-height-12-read`, `--space-4`, `--space-5`, `--space-6`.

**Keyboard and screen reader.** The list of pages is a `<nav>` named "Guide for teams", the open page
has `aria-current="page"`. Previous and Next are a `<nav>` named "Previous, Next". The order in the
page is title and lead, the lists, the text. A drawing and a terminal are each a `<figure>`. The
name of a drawing (`aria-label`) says in one sentence what it shows, and where the numbers follow
time, which commit is at the bottom and which at the top. Its list of numbers, and the
name of a terminal's program, are its `<figcaption>`. Nothing in a figure takes the focus.

**Breakpoints.** At 960px and below there is one column, in this order: title and lead paragraph, On
this page, the text, Previous and Next, then the list of all pages under a hairline ink rule.
Nothing stays in sight and no list scrolls by itself. A reader on a phone wants the page that was
opened, and the other pages after it. The order is the same for articles. So that Tab follows the same
order as the eye, the list of all pages is in the page twice, before the text and after it, and one of
the two is always `display: none`. Printed, both lists,
Previous and Next, and Copy are left out.

---

## 54. Toast

Reference: `account.html` (Toast) (`.toast`).

**Use it** for one short line about something that just happened and left no trace
where the person is looking ('Joined repository "checkout-service" as member.'). Not for errors
that need an answer, and never as the only place something is said.

**Anatomy.** An ink box at most `--toast-width` wide at the bottom left of the
window, `--space-6` from its edges, at `--z-toast`: the line, and Close with a
hairline paper edge. While the analytics band (section 36) is open, it stands
`--space-6` above the band's top instead of the window's bottom edge.
Reference: `entry.html` (Analytics choice, "On a phone, with a toast").

**States.** Usual, and a failure (the same look, read at once: "The browser did not allow
copying. Open the invitation from the list to share its address."). It arrives over
`--duration-base` with `--easing-out` and stays until it
is closed or the page changes: nothing times out. A new one takes the place of the
old. Hover and focus on Close invert it; its ring is paper.

**Tokens.** `--toast-width`, `--color-ink`, `--color-paper`, `--z-toast`,
`--space-3`, `--space-4`, `--space-6`, `--font-size-13`, `--line-height-13`,
`--duration-base`, `--easing-out`, `--layout-target-min`.

**Keyboard and screen reader.** `role="status"`; `role="alert"` for a failure. It
does not take focus. Escape closes it when focus is in it, and closing gives focus
back to where it was.

**Breakpoints.** At 600px and below it is as wide as the page less its margins.

---

## 55. Session lists and search

Reference: `views.html`. The side menu (section 4) opens these; each takes the
place of the two panes or, for a commit, a branch, a worktree or a pull request,
of the detail pane.

**Anatomy.** *A session in a list*: its title (the first prompt when it has none), then the
agent mark, who, when, how many segments, and at most two badges ("shown in part",
"no conversation", where it ran). Sub-sessions stand under their parent behind a
hairline line.

*The name of a sub-session.* One that made commits of its own has its own title and the
badge "sub-session", because nothing else says what it is. One that made none is named
after where it began: "Sub-session in segment 2: Make retries safe to repeat", with the
subject of its parent's commit. The word is then in the name, so it has no badge, in a
list or anywhere else. Opened, its only part is called "Whole sub-session".

| View | What it adds |
|---|---|
| All sessions | sessions no other session started; Show N more |
| On Hold | only you see it: commits not pushed (boxes), work not committed (dashed boxes), what the server opens on its next read, and work set aside for long, folded |
| Waiting | section 44 |
| Repository details | section 52 |
| Archived sessions | who archived it when, Restore |
| Search | hits with a kind badge (PR, Branch, Commit, Segment, Note), the words marked with `--color-mark`, a snippet; more was found than is listed |
| Commit | section 18, and in it: compare with a base, merged, rebased and picked relations as a `<dl>` ("Rebased as", "Before the rebase", "Cherry-picked from"), Fork as a box with two commands, where it was pushed from as a badge, and the notes (section 18) |
| Branch, Worktree, Pull request | a small label for the kind, the name, badges, then its commits or sessions |

*A commit without a session* says in one sentence where it was probably pushed from, and the sentence may
name computers. Up to three are named. Of more, it names the two that cxt heard from last and counts
the others: "&hellip; mina &middot; mina-laptop, alex &middot; build-3 and 18 more." Under it a fold, closed,
"All 20 computers", opens the whole list: the name, whose it is, when cxt last heard from it, and
Rename for one's own. Where the names fit in the sentence there is no fold. A visitor of a public
repository gets the number and no list. Under the sentence stands "No agent session explains this. A
note says why, for everyone who can read the repository." with the button Write a note, small.

*A search hit* holds one link: where it is (a sha, a branch, the session and its segment) and
its title, in one. The badge stands before the link; the time, the person and the excerpt stand
after or under it. The excerpt is plain text and never part of the link: a link stretched over
the whole hit was tried, and nobody could select a line of the excerpt to copy it. The ring
stands around the link as on any other, not around the hit.

**States.** Loading; empty, one line each; could not load, with "What the server
said" in a disclosure; a search that is too short; not set up yet: two numbered
steps with command blocks; no commits yet, because GitHub was not read.

**Tokens.** `--color-mark`, `--color-on-mark`, `--color-ink`, `--color-ink-soft`,
`--color-hairline`, `--border-style-pending`, `--status-*`, `--agent-claude`,
`--agent-codex`, `--card-padding`, `--font-size-12`, `--font-size-14`,
`--font-mono`.

**Keyboard and screen reader.** Each view has an `<h1>`; the chosen one has
`aria-current="page"` in the side menu. The number of results is announced through
`role="status"`. A marked word is a `<mark>`.

**Breakpoints.** At 960px and below a view takes the whole page. At 600px and below
row actions go under their text.

---

## 56. Forms: how they are put together

Reference: `repository.html` (Settings), `account.html`, `organization.html`.

**Anatomy.**

- One column, at most `--layout-width-4`, `--space-5` between fields. Labels above,
  hints under, errors under the hint.
- A page of settings is a list of sections, each with its name and one line at the
  left (`--layout-width-1`) and its form at the right, over a hairline ink rule.
- A section may hold a single field. It looks the same: its name and line at the left, the
  one field at the right, nothing in place of the others. A section with no field left goes.
- *Links to the sections.* A page with more sections than a window shows (the settings of an
  account, a repository or an enterprise) has a link to each of them under its title, in the
  order of the page: `--font-size-13`, in one row that wraps, `--space-1` by `--space-5` apart,
  `--space-5` above the first section.
- *Each section has an address of its own*, such as `#notifications` or `#danger`, for links in
  e-mails, notes and the documents. Once it has been given out it is not renamed. A page that
  opens at a section keeps that section at the top while what stands above it is still
  loading, until the reader scrolls, presses or types.
- One form has one Save (section 40). What acts at once stands outside it.
- Actions that cannot be undone come last and ask first (section 27).
- An optional field says "(optional)"; a required one says nothing.
- A question with several answers is a group of checkboxes that looks like one field (section 37).
- A select with no answer yet says "Choose one" and has no value, so that nothing is answered by
  accident.

**States.** The save bar carries them (section 40): nothing changed, changed, saving,
refused. After a refusal the values stay, and each wrong field says what to do.

**Tokens.** `--layout-width-1`, `--layout-width-4`, `--space-1`, `--space-5`,
`--space-6`, `--border-width-hairline`, `--color-ink`, `--color-ink-soft`,
`--status-bad-text`.

**Keyboard and screen reader.** The links are a `<nav>` named "On this page", around a list.
The form is a `<form>` named by its section's heading.
Tab follows the order on the page. After a refusal the first wrong field takes focus.

**Breakpoints.** At 960px and below a section's name goes above its form.

---

## 57. Scrollbar

Reference: `app.html` for the movement, `scrolling.html` for every state standing still.

**Anatomy.** Only a thumb: no track, no arrows, and no room kept for it, so nothing
shifts when it appears. It lies over the content at the right edge of the area that
scrolls, or at the lower edge when the area scrolls sideways, `--scrollbar-inset` from
that edge. The edge is the one a person sees: a line, a border or the window. The commit
list's thumb stands beside the line between the panes, a sheet's beside its border, a
page's at the window's edge.

- It is `--scrollbar-width` thin and `--scrollbar-length` long, the same however long the
  content is. Its place says how far down you are: at the start and at the end it stands
  `--scrollbar-inset` from the area's corner.
- Its way is the whole height of the area, over a sticky head too. On a page it stands at
  the window's edge, and its way ends above the consent band.
- The pointer can take hold of it over `--scrollbar-grab-width`, from the edge inward.
  Less than `--layout-target-min` is allowed here: the thumb adds nothing that the wheel
  and the keys do not do.

**Color.** `--scrollbar-color` with a rim of `--scrollbar-halo-width` in
`--scrollbar-halo-color`: ink with a paper rim, in both themes. Over text the rim keeps
the two apart; over a selected row, which is ink, the rim is what is seen. The page's own
thumb crosses the slab in the same way. An area that lies wholly on the slab takes
`--color-on-slab` with a rim of `--color-slab`.

**States.**

- at rest: nothing;
- it scrolls, by wheel, touch, keys or a jump to a commit: the thumb is there with the
  first movement, at once;
- `--scrollbar-hide-delay` after the last movement it fades over `--duration-base`;
- the pointer is on it or drags it: it stays; when the pointer leaves, the wait starts
  again;
- dragging moves the content as far as the thumb's place says;
- the content fits: no thumb, ever;
- the commit list's thumb is also the divider's handle (section 23).

**Where.** Everywhere the same: the commit list, the context pane, the side menu and its
drawer, a view, a sheet, a long menu, a wide table, a code block, the activity calendar,
the text of the consent band, and a page that scrolls as a whole. Except:

- a row of tabs or chips (sections 3, 11 and 13) has none: the thumb would lie on the
  words. The item cut off at the edge says that there is more, and the current one is
  scrolled into view;
- the consent band beside its buttons (wider than 800px, in a low window): the text's
  column has no line at its right, so the thumb stands at the end of the column. Over the
  buttons the text scrolls from edge to edge of the band;
- a text area and an open select are the browser's, with the browser's bar;
- a screen without hover, and high contrast mode (`forced-colors`): the system's own bar.

**How it is built.** Scrolling stays the browser's; the thumb is only drawn over it.

- Two boxes: a frame that keeps its place, and in it the box that scrolls. The thumb is a
  child of the frame, after the box, so it does not scroll away and is not cut off. For
  the commit list the divider is the frame, and the thumb stands to the left of its line.
- The browser's bar is hidden (`scrollbar-width: none`) only where the thumb is drawn. Set
  the class that hides it before the first paint, as the theme is, or the page moves
  sideways when the bar goes. Without the script the browser's bar stays.
- The thumb is outside of the box, so hand the wheel over it on to the box.
- The border goes on the frame and the padding into the box, so that neither pushes the
  thumb away from the edge. An area whose content keeps to a measure (a view on a wide
  window) scrolls over the whole width all the same.
- Follow the scroll event and set a transform, nothing else. Do not measure or change
  anything in the list.

**Tokens.** `--scrollbar-width`, `--scrollbar-length`, `--scrollbar-inset`,
`--scrollbar-grab-width`, `--scrollbar-halo-width`, `--scrollbar-color`,
`--scrollbar-halo-color`, `--scrollbar-hide-delay`, `--duration-base`, `--z-sticky`,
`--color-on-slab`, `--color-slab`.

**Keyboard and screen reader.** The thumb is `aria-hidden` and no focus stop. An area
that scrolls and holds nothing to focus is itself a stop, with a role and a name
(sections 25 and 41), so that the arrow keys scroll it. Wheel, touch, keys and find in
page work as without it.

**Breakpoints.** At 960px and below the page scrolls in place of the panes, and has the
thumb.

---

## 58. E-mail

Reference: `emails/` (`layout.html`, `samples/`, `screenshots/`). Its README has the values
written out, the subjects, and the rules of the markup.

**Anatomy.** One column, at most as wide as the phone breakpoint, 600px, at the left of the
window on `--color-paper`. No card and no box: an e-mail is a page. From the top:

1. the logo's mark, alone, `--space-8` high, linked to cxthub.io;
2. a strong ink rule, and under it the one heading, bold, `--font-size-24`;
3. one to three short paragraphs, `--font-size-16`. A notice to everyone has a list below
   them: one to four sentences, each with a square, indented by `--space-5`;
4. the facts, when there are two or more, or the one date of a notice: the label in `--color-ink-soft` at the left, the
   value in ink at the right, an ink hairline above the first and a `--color-hairline` rule
   under each;
5. one button, filled with ink, and under it "If the button does not work, open this
   address:" with the full address;
6. a note: what to do if the e-mail was not expected, or how to go on;
7. after a hairline the footer: why the reader gets this, where to write, and links to
   CXTHub, Terms and Refunds.

**Variants.** *The date leads*: when a date is the message (the last notice before something
is deleted for good), it stands first in the heading, regular, `--font-size-40`. *No
action*: without the button and its address, when nothing can be done any more or the
reader may have no access any more.

**Words.**

- The subject never holds a name that a person chose, so nobody can send their own message
  through CXTHub. Names stand only in the body.
- A person is named by their handle, "@alex", never by the display name, which is free text.
- A button says what happens, also when it is read alone: "Review invitation", never "Click
  here". A second action is a text link in the note.
- A deletion is not red. Its words say what is lost, until when, and what can still be done.
- What a machine printed (an endpoint, an error, a setting's value) is in `--font-mono`.
- "December 29, 2026"; with a time, "December 29, 2026, 4:43 PM UTC". A limit until which the reader
  can still do something has the time (section 1). A day by which nobody has to act is the day alone.
- No picture but the logo, no icon, no marketing, no "unsubscribe": these e-mails are part
  of the service.

**States.** Light and dark. An e-mail program may also ignore the dark theme or invert the
colors by itself. All of them stay readable:

- the button's edge is `--color-ink-muted`, not ink, so that it keeps its shape when only
  the ground is darkened;
- the logo is one picture for every ground: the mark in ink over a soft-white disc a little
  wider than the mark;
- with images off, the logo's alt text stands in its place as the wordmark. Nothing else is
  a picture.

**Tokens.** The values are written out, because e-mail programs drop custom properties;
`scripts/emails.mjs` compares them with `tokens/tokens.css`. `--color-paper`, `--color-ink`,
`--color-ink-soft`, `--color-ink-muted`, `--color-hairline`, `--font-size-40`,
`--letter-spacing-display-small`, `--font-size-24`, `--letter-spacing-title`,
`--font-size-18`, `--font-size-16`, `--line-height-16`, `--font-size-14`,
`--line-height-14-read`, `--border-width-strong`, `--border-width-hairline`, `--space-2`,
`--space-3`, `--space-4`, `--space-5`, `--space-6`, `--space-7`, `--space-8`, `--space-9`.
Every line is at least one and a half times its size, so that Korean fits; the heading and
the leading date have no token for that.

**Keyboard and screen reader.** One `h1`. The layout tables are `role="presentation"`; the
facts are a table with row headers. `lang` is on the column too, because some programs drop
the document around it. The button is a link, higher than `--button-height-touch`.

**Breakpoints.** At 600px and below the sides shrink from `--space-7` to `--space-4`.
Nothing stacks or hides.

---

## 59. Countdown

Reference: `maintenance.html` (`.countdown`), `app.html` with "Server down for maintenance"
(`.countdown-s`). How long something still takes, to the second. Only for a time that is
known: without an end there is no countdown.

**Anatomy.** A label and the time. The label, "Time left", is always there, so that 14:32 is
not read as a clock time.

- *Large*, for a page whose one question is "how long?". The label at `--font-size-14`;
  under it the digits, regular, at `--font-size-72` on every width; under each number its
  unit, "h", "min" or "s", at `--font-size-13` in `--color-ink-soft`. All at the left. It is
  the largest thing on its page, and there is one.
- *Small*, for a band or a line. Label and digits in one line at `--font-size-13`,
  `--space-1` apart, the digits bold. The units are there for a screen reader only.

**The digits.**

- 14:32, 9:05, 0:42. With an hour or more 1:09:05. The first number has no leading zero, the
  others always have two digits.
- All digits have one width (`font-variant-numeric: tabular-nums`).
- They start at the same place whatever they say. When the hours go, the room they had stays
  empty at the end, so nothing beside the countdown moves. The small one keeps the room of
  the longest time it has shown, drawn with zeros and invisible.
- A second that has started counts whole, so 0:01 is the last thing shown.
- They change without an effect: no motion, no color that warns, no progress bar.

**States.** *Running*. *Over*: the countdown goes, and a sentence says what is true now. It
never stands at 0:00 and never counts below it.

**Tokens.** `--font-size-72`, `--line-height-72`, `--letter-spacing-display`,
`--font-size-14`, `--line-height-14`, `--font-size-13`, `--line-height-13`,
`--letter-spacing-ui`, `--font-weight-bold`, `--color-ink`, `--color-ink-soft`, `--space-1`.

**Keyboard and screen reader.** `<time role="timer" aria-live="off">`: it is read when a
person goes there, as "Time left 14 min 32 s", and never by itself. The colons are hidden
from a screen reader. It stands outside every live region, because a change inside one would
be read each second. The time at which it ends is always written out near it as well.

**Breakpoints.** None. The longest large one, 23:59:59, fits the narrowest phone.

---

## 60. Maintenance

Reference: `maintenance.html`; the band above a page, `app.html` with "Server down for
maintenance". What people see while the server is down. When it appears, and how the server
is asked, is cxthub's.

**Two forms.**

- *The page* stands in place of the app when somebody opens CXTHub, or goes to another
  screen, meanwhile. It is of the family of section 51.
- *The band* stands above a page that was open already. The page below stays as it is and
  can be read. It is one of the three notices above a page (section 21).

Neither knows anything about the reader: no account menu, no avatar, no tabs, no search.

**Anatomy of the page.** The bar with the logo alone. Then on paper, at the left and at most
`--layout-measure` wide:

1. the title;
2. one sentence: when it is planned to be back, or why that is not said;
3. the large countdown (section 59), only while there is a time to count to;
4. "You do not need to reload. The page you wanted opens by itself when the server is back.";
5. in `--color-ink-soft`, what becomes of what cxt records, and that a cloud session that ends
   before then may not be sent.

The title and the sentence keep their place in every state. There is no button, because
nothing is left to do, and no drawing.

**Anatomy of the band.** The first thing in the page, over everything else in it, the other
two notices included (section 21). `--color-panel` ground, a hairline ink rule below, `--space-3` by
`--space-6` around it, text at `--font-size-13`. The title in bold, the sentence, and what
becomes of this page; at the right end the small countdown. In a window
1280 wide or wider it is one line.

- It pushes the page down and covers nothing of it. It stays in sight when the page scrolls,
  and what else sticks to the top stands below it.
- It has no Close: it goes by itself when the server is back.
- What the page says depends on whether it needs the server: "This page stays as it is and
  goes on by itself when the server is back." or, on the landing page, the prices and the
  legal pages, "You can read this page meanwhile. What needs the server works again by itself
  when it is back."

**States.**

| State | Title | Sentence | Countdown |
|---|---|---|---|
| Planned, time left | CXTHub is down for maintenance | It is planned to be back by Dec 29, 1:30 PM UTC. | yes |
| Planned, the time is up | CXTHub is down for maintenance | It is taking a little longer than planned. | no |
| Not planned | CXTHub cannot be reached right now | This was not planned, so there is no time to give yet. | no |
| Back | none | the page the reader wanted opens by itself; the band goes. Nothing is shown for it; a screen reader hears "CXTHub is back." | no |

The end is in the reader's own time zone, which is named. Before it is clear that the server
is down, the page shows the quiet line of section 28. While the server is down the analytics
banner is not shown (section 36). A press on something that needs the server is answered in
its own place, in a note that says nothing was sent (section 21).

**Tokens.** `--color-panel`, `--color-ink`, `--color-ink-soft`, `--border-width-hairline`,
`--layout-measure`, `--font-size-13`, `--line-height-13`, `--font-size-24`, `--space-2`,
`--space-3`, `--space-4`, `--space-6`, `--z-menu`, and those of section 59.

**Keyboard and screen reader.** On the page the title is the `<h1>`, and the browser's tab
says the title, without the time. The sentence is `role="status"`; in the band the whole text
is, and the countdown stands outside it. So a change of state is announced once and the
seconds never are. A status is announced only when it was in the page before its words, so
the element comes first and the words follow. The band takes no focus.

When the server is back, a polite status that is not seen says "CXTHub is back.", once, and
only where the band or the page was shown before. Somebody who was told that the page goes on
by itself has to be told when it does. The status belongs to the app and not to the band or
the page, which are gone by then: it is in the document from the start, empty.

**Breakpoints.** At 960px and below the band has `--space-4` at its sides. At 600px and below
the countdown is a line of its own under the text. On a phone the title, the end and the
countdown of the page are visible without scrolling.

---

## 61. Left to cxthub on purpose

The design system does not decide these:

- **Graph layout**: which commits share a lane, when a squash or rebase joins
  one, what links commits, what the server sends.
- **Folds in the graph** (section 29): which commits a rebase or a force-push left, which of them
  are one version and which versions are one branch, whether it was a rebase or a force-push, and
  under which commit the fold stands. A commit of an open pull request keeps its row. How the
  lines of several open folds share the room right of the lanes is cxthub's too.
- **Selection and addresses**: which segment is selected first, what the
  address keeps, what is highlighted.
- **Where preferences are remembered** (theme, menu open or closed, divider
  position, what a conversation shows).
- **Font loading**: which typeface draws what is in section 1. Serving them, how the cuts
  are made and divided, which of them load first and for whom, and `font-display` are
  cxthub's.
- **Browser support**: every color is `light-dark()`. Supporting browsers
  without it (before Chrome 123, Safari 17.5, Firefox 120) is cxthub's call.
- **The logo files**: a light-theme asset without its white square, and a
  dark-theme asset that is not a white box (section 1).
- **Translations**: every word in a component comes from `en.ts` and its
  translations; this spec quotes the English.
- **Migration**: cxthub's current custom properties (such as its short names for
  ink and lines) do not collide with the token names, so both can live side by side
  while screens move over.
- **Cutting an uploaded picture to a square** (section 31): how, and how large.
- **When a maintenance is said** (section 60): how the server is asked, how long a silence
  is waited out, and where the planned times come from.
- **The addresses of the sections** of a settings page (section 56): their names, and how a
  page finds its place again while it loads.
- **Tools used** (section 19): what counts as an MCP server, a skill or a plugin, and when a segment is
  counted.
- **The guide** (sections 53 and 63): which pages and articles there are and in which order, which
  headings come into the outline, and how a page finds its place again while it loads.
- **Trials** (sections 25 to 27): who can start one, for what, how long it is and when its last days
  begin.
- **When to announce** changes that arrive while a page is open (sections 44, 46,
  47): the reference draws the states, not the timing.

---

## 62. Token index

Every semantic and component token. Primitives are not listed: nothing outside
`tokens/tokens.css` names them. The values, and what each token points at, are in
`tokens/tokens.json`.

| Layer | Tokens |
|---|---|
| Primitives | 132 |
| Semantic | 217 |
| Component | 44 |

### Semantic tokens

| Group | Tokens |
|---|---|
| Surfaces, text and selection | `--color-paper`, `--color-ink`, `--color-ink-soft`, `--color-ink-muted`, `--color-panel`, `--color-hairline`, `--color-on-ink-soft`, `--color-slab`, `--color-on-slab`, `--color-on-slab-soft`, `--color-on-slab-muted`, `--color-slab-rule`, `--color-mark`, `--color-on-mark`, `--color-mark-tint`, `--color-focus`, `--color-focus-on-slab`, `--color-scrim` |
| Status levels: text, ground and edge of each | `--status-info-text`, `--status-info-bg`, `--status-info-edge`, `--status-ok-text`, `--status-ok-bg`, `--status-ok-edge`, `--status-warn-text`, `--status-warn-bg`, `--status-warn-edge`, `--status-bad-text`, `--status-bad-bg`, `--status-bad-edge` |
| Agent marks | `--agent-claude`, `--agent-codex` |
| Activity levels, none to most | `--heat-0`, `--heat-1`, `--heat-2`, `--heat-3`, `--heat-4` |
| Graph lanes on paper and on an ink fill | `--lane-main`, `--lane-1`, `--lane-2`, `--lane-3`, `--lane-4`, `--lane-5`, `--lane-6`, `--lane-7`, `--lane-main-on-ink`, `--lane-1-on-ink`, `--lane-2-on-ink`, `--lane-3-on-ink`, `--lane-4-on-ink`, `--lane-5-on-ink`, `--lane-6-on-ink`, `--lane-7-on-ink` |
| The commit graph | `--graph-ground`, `--graph-lane-width`, `--graph-lane-min-width` (the least distance of the first eight lanes), `--graph-lanes-max-width` (the most room they take together), `--graph-line-width`, `--graph-link-dasharray` (up to the new version), `--graph-pick-dasharray` (to the source of a cherry-pick), `--graph-old-color`, `--graph-old-on-mark`, `--graph-old-on-ink`, `--graph-old-line-width`, `--graph-arrow-length`, `--graph-arrow-width`, `--graph-arrow-gap`, `--graph-cut-dasharray`, `--graph-pending-dasharray`, `--graph-node-commit-shape`, `--graph-node-commit-size`, `--graph-node-merge-shape`, `--graph-node-merge-size`, `--graph-node-merge-ring-width`, `--graph-node-merge-dot-size`, `--graph-node-squash-shape`, `--graph-node-squash-size`, `--graph-count-font-size` (the number in it), `--graph-node-old-shape`, `--graph-node-old-size`, `--graph-node-open-shape`, `--graph-node-open-size`, `--graph-node-closed-shape`, `--graph-node-closed-size`, `--graph-node-head-shape`, `--graph-node-head-size`, `--graph-node-pending-shape`, `--graph-node-pending-size`, `--graph-ring-offset`, `--graph-ring-width`, `--graph-highlight-ring-width`, `--graph-node-offset-y`, `--graph-row-height`, `--graph-row-height-two-line`, `--graph-relation-line-height`, `--graph-fold-height`, `--graph-fold-node-offset-y`, `--graph-fold-start-height`, `--graph-column-min-width`, `--graph-label-font-size`, `--graph-label-line-height`, `--graph-label-padding-x`, `--graph-label-padding-y`, `--graph-label-gap`, `--graph-label-swatch-size`, `--graph-label-border-width`, `--graph-label-link-border-style` |
| Type | `--font-sans`, `--font-mono`, `--font-weight-regular`, `--font-weight-bold`, `--font-size-11`, `--line-height-11`, `--line-height-label`, `--font-size-12`, `--line-height-12`, `--line-height-12-read`, `--font-size-13`, `--line-height-13`, `--font-size-14`, `--line-height-14`, `--line-height-14-tight`, `--line-height-14-read`, `--font-size-15`, `--line-height-15`, `--font-size-16`, `--line-height-16`, `--font-size-18`, `--line-height-18`, `--font-size-20`, `--line-height-20`, `--line-height-20-tight`, `--font-size-22`, `--line-height-22`, `--font-size-24`, `--line-height-24`, `--font-size-40`, `--line-height-40`, `--font-size-43`, `--line-height-43`, `--font-size-72`, `--line-height-72`, `--letter-spacing-label`, `--letter-spacing-ui`, `--letter-spacing-text`, `--letter-spacing-title`, `--letter-spacing-display-small`, `--letter-spacing-display`, `--font-underline-offset` |
| Gaps and padding | `--space-hair` (the smallest step, for a badge), `--space-half` (half a step, for lines of one item), `--space-1`, `--space-2`, `--space-3`, `--space-4`, `--space-5`, `--space-6`, `--space-7`, `--space-8`, `--space-9`, `--space-10`, `--space-11` |
| Marks, icons, controls and media | `--size-mark-small`, `--size-mark`, `--size-icon-small`, `--size-icon`, `--size-icon-large`, `--size-control-small`, `--size-control`, `--size-control-large`, `--size-media`, `--size-media-large` |
| Corners | `--radius-none` (every box), `--radius-round` (graph nodes and radio marks only) |
| Line widths and styles | `--border-width-hairline`, `--border-width-strong`, `--border-width-edge`, `--border-width-bar`, `--border-style-pending`, `--border-style-link` |
| The focus ring | `--focus-width`, `--focus-offset`, `--focus-offset-inset` |
| Shadows | `--shadow-none` (every surface), `--shadow-selected` (the bar of the chosen row) |
| Motion | `--duration-fast`, `--duration-base`, `--duration-slow`, `--duration-reveal` (landing figure, once), `--duration-stagger` (between its parts), `--delay-intent`, `--delay-loading`, `--delay-linger` (waits: they stay under reduced motion), `--easing-out`, `--easing-in-out` |
| Stacking | `--z-sticky` (sticky heads, the scrollbar's thumb, the divider and the consent banner), `--z-menu` (menus and tips), `--z-drawer` (the drawer), `--z-sheet` (sheets), `--z-toast` (toasts) |
| Page widths and fixed measures | `--layout-max-width`, `--layout-max-width-public`, `--layout-measure`, `--layout-name-max-width`, `--layout-top-bar-height`, `--layout-menu-width`, `--layout-drawer-width`, `--layout-pane-min-width`, `--layout-split-default`, `--layout-target-min`, `--layout-row-min-height`, `--layout-width-1`, `--layout-width-2`, `--layout-width-3`, `--layout-width-4`, `--layout-width-5`, `--layout-width-6` |

### Component tokens

| Component | Token | Points at |
|---|---|---|
| button | `--button-height-small` | `--size-control-small` |
| button | `--button-height` | `--size-control` |
| button | `--button-height-large` | `--size-control-large` |
| button, at 800px and below | `--button-height-touch` | `--layout-row-min-height` |
| button | `--button-padding-x-small` | `--space-2` |
| button | `--button-padding-x` | `--space-3` |
| button | `--button-padding-x-large` | `--space-4` |
| field | `--field-height` | `--size-control-large` |
| field | `--field-padding-x` | `--space-3` |
| check | `--check-size` | `--size-icon` |
| switch | `--switch-width` | `--space-8` |
| switch | `--switch-height` | `--size-icon-large` |
| switch | `--switch-thumb-size` | `--size-icon-small` |
| badge | `--badge-padding-x` | `--space-2` |
| badge | `--badge-padding-y` | `--space-hair` |
| menu | `--menu-min-width` | `--layout-width-1` |
| card | `--card-padding` | `--space-4` |
| card | `--card-padding-large` | `--space-7` |
| table | `--table-cell-padding-x` | `--space-4` |
| table | `--table-cell-padding-y` | `--space-3` |
| avatar | `--avatar-size` | `--size-icon-large` |
| avatar | `--avatar-size-medium` | `--size-control-large` |
| avatar | `--avatar-size-large` | `--size-media-large` |
| heatmap | `--heatmap-cell-size` | `--size-icon-small` |
| heatmap | `--heatmap-cell-gap` | `--space-half` |
| sheet | `--sheet-width` | `--layout-width-4` |
| sheet | `--sheet-padding` | `--space-7` |
| entry card | `--entry-card-width` | `--layout-width-3` |
| toast | `--toast-width` | `--layout-width-3` |
| scrollbar | `--scrollbar-width` | `--space-1` |
| scrollbar | `--scrollbar-length` | `--space-8` |
| scrollbar | `--scrollbar-inset` | `--space-half` |
| scrollbar | `--scrollbar-grab-width` | `--space-3` |
| scrollbar | `--scrollbar-halo-width` | `--border-width-hairline` |
| scrollbar | `--scrollbar-color` | `--color-ink` |
| scrollbar | `--scrollbar-halo-color` | `--color-paper` |
| scrollbar | `--scrollbar-hide-delay` | `--delay-linger` |
| divider | `--divider-grab-width` | `--layout-target-min` |
| divider | `--divider-handle-width` | `--size-mark-small` |
| divider | `--divider-handle-length` | `--space-9` |
| divider | `--divider-halo-width` | `--border-width-strong` |
| divider | `--divider-show-delay` | `--delay-intent` |
| stepper | `--stepper-height` | `--layout-row-min-height` |
| meter | `--meter-height` | `--size-icon` |

---

## 63. Outline of a page

Reference: `guide.html` (`.doc-outline`). For every long page that is read from top to bottom: a guide,
an article. A page of settings has links under its title instead (section 56), because its sections
are looked up, not read one after another.

**Anatomy.** Under the mono label "On this page", `--space-4` below the hairline ink rule that separates
it from what stands above, a list of the page's headings: the title, the sections and their
sub-headings, at `--font-size-13`. Each is a link to its heading.

*The line in front of a name* says its level by its length, so the shape of the page can be seen before
a word is read.

| Level | Line | The name begins at |
|---|---|---|
| 1, the title | `--space-5` | `--space-7` |
| 2, a section | `--space-4` | `--space-7` |
| 3, a sub-heading | `--space-2` | `--space-8` |
| the one that is being read, of any level | `--space-6`, `--border-width-edge` thick, ink | stays |

The lines are hairlines in `--color-ink-muted`. They begin at the left edge of the column and stand in
the middle of the first line of the name. A name that is longer than the column wraps, with
`--space-1` above and below.

**States.**

- Usual: `--color-ink-soft`. Hover: ink and underlined. Focus ring outside.
- *The heading that is being read*: ink, with the long thick line, and `aria-current="location"`. It is the
  last heading that has come within `--space-9` of the upper edge of the window. At the end of the page, where
  the last sections are too short to come up there, it is the last heading in sight, or the one that the
  address names. There is always exactly one.
- It changes at once as the page scrolls, without a transition, and it is not bold: a bold name is
  wider and could wrap anew.
- A list that is longer than its room scrolls by itself, with the sign of section 41. The heading that is
  being read is kept in sight in it.
- A page with a title and no other heading has no outline.

**Where it stands.** Beside the text, in sight while the text scrolls: in a guide under the list of
pages, at most half as high as the room of both (section 53). Alone it takes the whole height.

**Tokens.** `--color-ink`, `--color-ink-soft`, `--color-ink-muted`, `--font-size-13`, `--line-height-13`,
`--space-1`, `--space-2`, `--space-4`, `--space-5`, `--space-6`, `--space-7`, `--space-8`, `--space-9`,
`--border-width-hairline`, `--border-width-edge`.

**Keyboard and screen reader.** A `<nav>` named by its label, with an ordered list of links. The lines are
decoration and are not read. A link leads to the `id` of its heading, so the browser moves the page and
the place from which Tab goes on. The change of the heading that is being read is not announced.
High contrast mode draws the lines, because they are borders.

**Breakpoints.** At 960px and below it stands in the page, after the title and the lead paragraph, whole and
without a scrollbar of its own. There it is a list of contents. Printed, it is left out.
