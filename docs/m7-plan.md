# M7 plan: a look of its own

> **Since 0.2.0 (2026-11-04)** Classic is gone: Paper is Umbra's only look,
> with each person's accent, fonts and corners. This plan is kept as it was.

Written 2026-11-03, after Dan saw four mockups (a canvas: Instrument
panel, Eclipse, Paper and ink, and today's look) and chose **Paper and
ink, but themable, including the choice of font**. The reason: Umbra
shouldn't look like every other app made with Claude (near-black violet,
a violet-to-cyan gradient, Inter, rounded cards).

**Size: large.** Every screen's look changes, and the torrent list's rows
change shape. It splits into four steps, each ending in screenshots for
Dan to see before the next begins. Nothing changes in the engine, the
APIs or the qBittorrent compatibility.

## What "Paper and ink" is (from the mockup)

- **Light first.** Warm paper (`#f3eee3`, panels `#faf6ec`, sidebar
  `#ece5d6`), ink-navy text (`#1b2233`), one saturated accent, vermilion
  (`#c8391a`). Hairline rules instead of cards; a heavier rule under the
  top bar and above the detail panel.
- **Type:** a serif (Newsreader) for the wordmark, the sidebar's section
  titles and the detail panel's torrent name; a clean sans (Instrument
  Sans) for everything else; a mono (Spline Sans Mono) for every number.
- **Progress is a thin line under the torrent's name**, not a bar in a
  column: vermilion while downloading, green when seeding, grey when
  waiting, amber when stalled. This makes the list two-line (about 54 px
  a row) and the Progress column a plain percentage.
- **No gradient in the interface.** The logo keeps its own colours. The
  rule in CLAUDE.md ("the gradient is for the logo, bars, the primary
  button and active states") changes with this step.
- **Dark theme is warm charcoal**, not violet-black (to be drawn in
  step 1; the mockup only showed light).

## What "themable" means (decided here, Dan can change it)

A person picks, in a new **Settings → Appearance** page, saved with their
other preferences on the server (so it follows them between browsers):

1. **Mode:** light, dark or follow the device (already there).
2. **Look:** a preset that sets palette, corners and type together.
   Two ship: **Paper** (the default) and **Classic** (today's violet look,
   kept so nothing is lost and the preset system is proven by two very
   different looks). More can be added by writing one block of tokens.
3. **Accent colour:** six swatches per look, and a custom colour. Umbra
   works out the readable text colour for it in each mode and refuses
   (with a plain message) a colour that can't pass 4.5:1 contrast.
4. **Fonts, three slots:** *Interface*, *Headings* and *Numbers*, each a
   choice from a short list of fonts bundled in the app (below), plus
   "Your device's font" for each.
5. **Corners:** sharp, soft or round (a scale for the radii).

Not included: arbitrary custom CSS, uploading fonts, a theme per device.
(Later, if wanted: sharing a look as a file.)

### The fonts offered (bundled: nothing is fetched from outside)

| Slot | Choices |
|---|---|
| Interface | Instrument Sans (Paper's), Inter (Classic's), IBM Plex Sans, Source Sans 3, your device's font |
| Headings | Newsreader (Paper's), Source Serif 4, Fraunces, the Interface font, your device's serif |
| Numbers | Spline Sans Mono (Paper's), JetBrains Mono (Classic's), IBM Plex Mono, the Interface font, your device's mono |

Each is the Latin subset from `@fontsource`, three weights at about
25 KB a file, so about 1 MB more in a 33 MB binary. A browser only
downloads the files of fonts in use. Torrent names in other scripts
(Cyrillic, CJK) use the device's fallback, as they do today.

## Steps

### 1. The theme engine (medium)

- `tokens.css` becomes presets: `[data-look="paper"]` and
  `[data-look="classic"]`, each with its light and dark palette, radii
  (`--radius-1..4`) and font stacks. The hard-coded `rounded-[7px]`-style
  classes (about 70) move onto the radius tokens.
- Preferences gain `look` (preset name, accent, three fonts, corners).
  `api/openapi.yaml` is changed first, then `just gen`; the Go side only
  checks the shape (names from a fixed list, a colour matching
  `#rrggbb`).
- `lib/theme.ts` applies them (a data attribute and a few CSS variables
  on the page); the small script in `index.html` that avoids a flash at
  load is kept in step.
- **Tests:** every preset's every text/background pair passes WCAG
  contrast in light and dark (a test computes them, so an edit to a
  token can't quietly break it); the accent check; the preferences
  round-trip; an unknown look in saved preferences falls back to Paper.
- **Dan sees:** `/dev/components` shows every building block in both
  looks and both modes, side by side.

*Done 2026-11-03* (24b24de, then a12c406 after a review: appearance waits
for the saved preferences instead of flashing the defaults; no hard-coded
colours left in components, and a test keeps it so). The contrast test
caught Paper's green on the sidebar tone, and accents in the middle range
that no ink could read on: the accent is now fitted for both.

### 2. Fonts and the Appearance page (small to medium)

- Bundle the fonts above; the page's pickers show each name in its own
  face; a live preview strip (a torrent row, a heading, some numbers).
- Settings → Appearance with the controls above, saved like other
  preferences; "Reset to Paper".
- **Tests:** choosing and saving each slot; a font that's missing falls
  back to the device's; the page works by keyboard.

*Done 2026-11-03.* Ten families, not twelve (the table above always
listed ten; "twelve" was a miscount): about 1 MB of fonts in the binary. A
test checks that every font offered is bundled and the other way round.
Rather than refusing an unreadable custom accent, the page says where it
was adjusted ("shown a little darker in the light theme").

### 3. The Paper look across the app (large)

- **The torrent list:** two-line rows with the progress line; the header
  with a rule under it; the selected row on the sidebar's tone; the
  virtualizer's row height changes (and the column widths with it).
  Columns stay user-chosen; Progress remains available as a percentage.
- **Top bar, sidebar, detail panel:** as in the mockup. Serif section
  titles in the sidebar, the disk figure in the serif at the bottom.
- **Buttons, inputs, menus, dialogs, toasts, settings pages, Logs and
  Backup:** solid ink or accent buttons in place of the gradient;
  hairline borders; the same radii tokens.
- **The phone layout (under 768 px):** the card list gets the same line
  progress and type; the full-screen detail follows.
- Classic keeps its current look, so every component supports both: the
  list's progress line is the one structural change both share.
- **Tests:** the existing suite must still pass; component tests that
  read structure change where the row's markup does (progress bar
  becomes a line).

*Done 2026-11-03.* Paper's shape (serif italic section titles, small
capital labels, the strong rules, the sidebar's ground and chosen item,
the wordmark's size, square bar ends, which colour is down and which up)
is a set of tokens per look in tokens.css, beside the palettes, and four
utilities in globals.css (section-title, column-label, rule-t, rule-b), so
a look is still one place to edit. Every figure (sizes, speeds, times,
dates, counts) is in the Numbers font, in both looks. Rows are 46 px (60
with a note); the Progress column is the percentage.

### 4. Checks and documents (small)

- Screenshots at device scale 1, light and dark, desktop and 500 px, for
  Paper and Classic: the main screen, a dialog, Settings, Logs, the
  sign-in page. Dan looks at them before this is called done.
- `docs/ui-plan.md` and CLAUDE.md's "UI" and "Branding" sections are
  rewritten (the visual spec is no longer the Claude Design canvas
  alone; the mockups and this plan are). The rule "keep the mockups'
  copy word for word" keeps its meaning for text, not for the look.
- README's screenshots, if any, and the logo's place in each look.
- `just lint` and `just test` clean, as always.

*Step 4 done 2026-11-03.* 100 screenshots (every page, both looks, light
and dark, desktop and 500 px, plus the sign-in page) looked over on
contact sheets. Two fixes: the Logs page's title joined the Headings
font, and each look's own fonts and corners moved into its block in
tokens.css (a page with no choices applied yet, such as the sign-in page
in a new browser, showed Paper's fonts on Classic's colours); a test
keeps tokens.css and look.ts in step. docs/ui-plan.md and CLAUDE.md
describe looks.

## Decisions (Dan, 2026-11-03)

1. **New installs start light** (Paper is light-first); "follow the
   device" stays a choice. This replaces the 2026-10-28 "start dark".
2. **Classic stays** as a second look.
3. **Twelve font families** as listed, Inter included.
4. **Progress is a line under the name** in every look.
5. **Accent:** left to Claude: six swatches per look plus a custom colour
   that passes contrast (the checked colour keeps nobody from an
   unreadable button).

The questions as asked:

1. **Default mode for new installs.** Today new installs start dark
   (Dan, 2026-10-28). Paper is light-first, so: light, dark, or follow
   the device? *Recommended: follow the device*, with Paper's warm
   charcoal for dark.
2. **Classic stays as a second look**, so the engine has two real
   presets, not one with options? *Recommended: yes.* The cost is
   keeping two palettes honest (a test does that).
3. **The fonts above** (twelve families), or a shorter list? Fewer fonts
   means less to bundle and check; the "device's font" choice is always
   there.
4. **Progress as a line under the name** in every look (one list layout),
   rather than keeping the old bar column in Classic? *Recommended:
   yes.* One layout is far less to maintain and test.
5. **Accent:** six swatches per look plus any custom colour that passes
   contrast, or swatches only?

## Not part of M7

Instrument panel and Eclipse as presets (the segmented bar and the
eclipse ring are components of their own; they can be added as presets
later), sharing looks as files, per-device looks, custom CSS, changes to
the logo.
