# M2 plan: the web UI

Written 2026-10-28; approved by Dan the same day, with these answers:

- **Trackers: (a)**, fix anacrolix and build against the patched copy.
- **Disk banner warns only**; the pausing promise comes with M4.
- **"Move to…" is a text box** with suggested folders, no folder browser.

And on 2026-10-29, while building step 1:

- **Single sign-on is linked once** to the account, from Settings →
  Security while signed in with the password; other Authentik users are
  refused.
- **.torrent addresses on the home network** (private IPs) are fetched
  directly; everything else, and every name lookup, through the VPN.

The visual spec is the Claude Design canvas; `docs/ui-plan.md` turns it into
components, theme tokens and API calls. This plan says how M2 gets there,
in what order, and what the server still needs.

## Size: large

**Why:** it's every screen in the design, and the server has gaps the
screens expose:
- each torrent's details;
- the add flow's file picker for magnet links;
- the logs;
- single sign-on;
- editing trackers.

Expect several sittings and three stops to check in with you (marked
**Checkpoint**).

## One change from the earlier plan: no mock server

`docs/ui-plan.md` planned to build the UI against a made-up mock server,
because the engine didn't exist yet. It does now, so the UI is built
against the real API.

To give the screens realistic data without touching real swarms, a new
`just demo` will:
- start Umbra local-only (`UMBRA_LOOPBACK_ONLY`);
- start a few seeders on 127.0.0.1;
- add about 40 made-up torrents in mixed states (downloading, seeding,
  paused, queued, one with an error), so the list moves for real.

Separately, a test fills the list with 2,000 made-up rows to prove it stays
fast; nothing has to run for that.

## What M2 delivers

When M2 is done, you can run Umbra from the browser day to day:
- **Every screen in the design.**
  - The torrent list, its sidebar, the detail panel's four tabs, and the
    top and status bars.
  - The Add and Remove dialogs.
  - The speed and VPN popovers, the right-click menu and the Columns menu.
  - Drag-and-drop, toasts, banners, and the empty and no-match states.
  - The Settings pages and Logs.
  - The phone layouts.
- **All of it in dark and light**, checked at device scale 1, at 1440 and
  500 px wide.
- **Single sign-on** through Authentik.
- **The behaviour in the UI plan.**
  - Keyboard shortcuts.
  - Live updates that don't make rows jump.
  - Undo for reversible actions.
  - A browser notification when a download finishes.
  - Paste a magnet anywhere.
  - Columns that can be shown, hidden, reordered and resized, saved per
    user.

## Steps

### 1. Fill the server's gaps (medium)
First `just demo` (above), so every later step has data to look at. Then
the API calls each screen needs (`docs/ui-plan.md`, "Backend calls") that
don't exist yet:

- **Details:** `GET /torrents/{hash}` with its trackers, peers and files
  (the engine already has all three).
- **Actions:**
  - Set category.
  - Add and remove tags.
  - Move to a folder.
  - Queue up, down and bottom (the engine only has "top" today).
  - File priorities.
  - Copy the magnet link.
  - Export the .torrent.
  - Add, edit and remove trackers, and Reannounce (the patched anacrolix
    from question 1 makes these work in place).
- **Adding:**
  - *Check a torrent before adding it:* name, size, file list, and
    whether it's already there.
  - *Magnet links:* the details are fetched first, and no data is
    downloaded until you've chosen files (or pressed "Add now"). This
    needs one small engine change: a torrent that fetches its details and
    then waits.
  - *Torrent URLs:* fetched **through the engine's own network**, so
    behind the VPN they go through the VPN too.
  - *Duplicates:* "Add the new trackers to it".
- **Logs:** Umbra keeps its recent log lines in memory (about 5,000), with
  a filter by level, by torrent and by text, a live feed, and a download.
  Secrets never reach it.
- **"Download finished":** a live-update event, for the toast and the
  browser notification.
- **Single sign-on (OIDC):** written fresh for Umbra (not copied from
  Reelkeeper, which would break the independence rule), tested against
  Authentik's behaviour. This includes turning password sign-in off and
  the `reset-auth` way back in.

### 2. Building blocks (small)
- The shadcn pieces in the design's style.
- A hidden page, development only, showing every piece in dark and light,
  so the look is checked once rather than on every screen.

### 3. The main screen (large)
Built to the design:
- Top bar, sidebar with counts, and toolbar / bulk-action bar.
- The virtualized list, with sort, resize, the Columns menu and saved
  columns.
- The bottom detail panel's four tabs, resizable and collapsible.
- The status bar.
- Live updates, with rows staying put while the pointer is over the list.
- Keyboard shortcuts.

**Checkpoint 1:** you try it with `just demo` before dialogs and settings
are built on top. Layout and feel are cheapest to change here.

*Done 2026-10-29* (Dan tried it from another device): the
layout stands ("basically a qBittorrent clone, fine"); the Trackers tab
goes without the "Downloaded" column (it needs tracker scrapes); the disk
banner's level is a setting (Settings → Downloads, default 5 GB, 0 off).

### 4. Dialogs, menus and overlays (medium)
- Add: drop zone, magnets fetching their details, the file tree, the
  duplicate notice.
- Remove: keep or delete files, with the size shown.
- Speed and VPN popovers.
- The right-click menu and its sub-menus.
- Toasts with Undo.
- The VPN-down and disk banners.
- The empty and no-match states.
- The magnet-link handler.

### 5. Settings and Logs (medium)
- **Downloads:** folders, the incomplete folder, categories.
- **Speed:** as drawn, with the schedule.
- **Queue.**
- **Connection.**
- **VPN:** as drawn: upload, status, kill switch, "Start without VPN".
- **Security:** password, single sign-on, API key, bypass list, trusted
  proxies.
- **Logs:** as drawn.

The Seeding page comes with M4, when there are share limits to set.

*Built 2026-10-29*, waiting for Checkpoint 2. Pages in `web/src/pages/settings/`
and `pages/LogsPage.tsx`, their pieces in `components/settings/parts.tsx`.
Changes save on their own (switches at once, boxes on leaving them or Enter);
a refused value shows the server's reason under it.

**Checkpoint 2:** you try adding, removing, the settings and the VPN page.

### 6. Phone (medium)
- Cards instead of rows.
- Filter chips.
- A full-screen detail view.
- The floating Add button.
- The ☰ menu.

*Built 2026-10-29.* Below 768px wide (`hooks/phone.ts`) the main screen
draws `components/phone/`: the top bar with ☰ (pages, slow mode, theme,
sign out), filter chips (statuses, then categories and tags), cards, the
Add button, and a torrent full screen with the same four tabs in their
`compact` look. Tapping a card adds a history step, so the phone's back
gesture returns to the list. The ⋯ menu has the right-click menu's
items. Settings and Logs keep their pages, with the phone's top bar.

### 7. Finish (small)
- Check every screen at device scale 1, in dark and light, at 1440 and
  500 px wide.
- Keyboard-only use.
- Screen-reader labels.
- Contrast.

*Done 2026-10-29.* axe-core found nothing left on any screen (dark and
light, 1440 and 500 px, the dialogs open), and each page was walked with
Tab. Fixed along the way: four light-theme text colours a shade darker
(contrast), a main region and heading on every page, the detail panel's
tab list, and two keyboard faults (Space on a row's checkbox paused the
torrent shown; a Tab stop per row). Also, at Dan's request: Ctrl/Cmd+A
ticks every torrent shown again, and a torrent whose files can't be
written says why in plain words. Multi-select on the phone waits for a
fuller phone design (Dan).

**Checkpoint 3:** M2 done, ready for M3 (the qBittorrent API).

## Questions for you

1. **Editing trackers and Reannounce.** anacrolix can't announce on demand,
   and its tool for replacing trackers leaves the old ones registered, so
   they go silent for good. Options:
   - **(a)** Fix it in anacrolix: a small change, offered upstream. Until
     it's accepted, Umbra builds against our patched copy (a `replace`
     line in go.mod, the copy kept in this repository). Everything works properly;
     we maintain a small patch until upstream takes it.
   - **(b)** Removing or editing a tracker rebuilds the engine (every
     torrent pauses for a few seconds). Reannounce is left out of the UI.
   - **(c)** Leave tracker editing and Reannounce out of M2. Adding
     trackers still works.

   *Suggestion:* (a). Reannounce is in the design's right-click menu and
   Trackers tab, and editing trackers is what people expect from a
   qBittorrent replacement.

2. **The disk banner's promise.** The design says "Disk almost full: 4 GB
   free. Downloads will pause at 1 GB." Pausing at a limit is M4's "keep
   N GB free" guard.
   *Suggestion:* in M2 the banner warns ("Disk almost full: 4 GB free")
   and the pausing promise is added with M4. Alternatively, build a simple
   fixed "pause new data under 1 GB free" guard now (small).

3. **"Move to…".** Browsing the server's folders from the browser means an
   endpoint that lists any folder on the server.
   *Suggestion:* a text box for the full path, with the default folder,
   the incomplete folder and the category folders offered as choices, and
   the same check Settings uses ("doesn't exist", "can't write"). No folder
   browser.
