# M8 · Creating torrents (medium–large)

Plan, 2026-11-03. **Tabled** (Dan, 2026-11-03): written down, not
started. The recommendations below stand until Dan decides otherwise.

## What it does

Make a `.torrent` from a file or folder Umbra can already see, then seed
it straight away and/or download the `.torrent` to give to a tracker or a
friend.

1. **Choose what to share.** A folder browser that starts at the
   default download folder and can go into any category's folder.
   Choose one file or one folder.
2. **Fill in the details:**
   - **Trackers:** one per line; a blank line starts a new tier, as
     qBittorrent does.
   - **Private torrent:** on by default when there are trackers; it
     keeps the torrent off the DHT and peer exchange.
   - **Comment.**
   - **Source:** some private trackers ask for this.
   - **Show advanced:** piece size, Automatic by default (anacrolix's
     choice from the total size). Private trackers sometimes set limits.
3. **Make it.** Umbra reads every file once to work out the piece
   hashes. This can take minutes for a big folder on the NAS. The dialog
   shows progress and can be closed: the work carries on, and a toast
   says when it's done. Cancel stops it.
4. **When done:** "Download .torrent", and with "Start seeding" (on by
   default) the torrent is added to the list as seeding, with the
   category and tags chosen in step 2.

## The parts

### Engine and service (`internal/torrents/create.go`)

- **The build** uses anacrolix's `metainfo` package: the file list,
  piece size and hashes, v1 torrents (the same kind most private
  trackers want; hybrid v2 stays in "Later").
- **One at a time.** A second request waits its turn. The disk is the
  limit, and two at once on the NAS would each run at half speed.
- **The finished `.torrent`** is kept until it's dismissed or Umbra
  restarts, not saved in the database. Once seeding, the torrent is in
  the engine like any other, and the Export button already gives its
  `.torrent`.
- **Seeding without checking twice.** Umbra has just read every piece,
  so it records them as good instead of reading the whole folder again.
  It does that only if every file's size and modified time are the same
  as when hashing started. If anything changed, it checks the normal way.
- **Where files are read.** Only inside the download folder and the
  category folders. The web UI is public behind Authentik, so this keeps
  a signed-in browser from reading or sharing anything else Umbra's
  container can see. Paths are cleaned and symlinks resolved before the
  check, so `..` or a link can't step outside.
- **Empty folders and hidden files.** Empty folders can't be in a
  torrent. Files whose names start with `.` (`.DS_Store`, `._*` from
  Macs) are left out; qBittorrent keeps them. See open question 2.

### API (`api/openapi.yaml`)

| Call | What it does |
|---|---|
| `GET /folders?path=` | What's in a folder, inside the allowed roots: folders first, then files with sizes. |
| `POST /creations` | Start one; answers with an id. |
| `GET /creations` | The list, with progress. Progress also arrives on the live-update stream every second while one runs. |
| `GET /creations/{id}/torrent` | Download the `.torrent`. |
| `DELETE /creations/{id}` | Cancel one, or dismiss a finished one. |

qBittorrent 5's `torrentcreator` API is **not** copied: none of the apps
that talk to Umbra use it (Radarr, Sonarr, Prowlarr, autobrr,
cross-seed). It can come later if a caller turns up.

### Web UI

- **Opening it:** "Create torrent…" opens a new dialog, from a small menu
  on the Add button (desktop) and from the phone's Add button.
- **The dialog has two steps:** the folder browser, then the details
  with a summary ("12 files, 41.3 GB, 2,644 pieces of 16 MB").
- **While it runs:** the dialog shows progress, and the status bar notes
  "Creating a torrent: 38%". Clicking the note opens the dialog again.
- **Design:** no mockup covers this. It's built from the existing
  dialog, row and button parts in the current looks, then checked in
  Paper and Classic, light and dark, desktop and phone.

## Tests

- A made-up folder (a few files, sizes that don't fit pieces exactly, an
  empty file, a subfolder) creates a torrent with the right hashes. The
  test checks anacrolix's own verification, then that a second Umbra
  downloads it from the first on loopback.
- **Seeding without a second check:**
  - The torrent seeds at once when the files are unchanged.
  - Touching a file in between makes it check the normal way.
  - Changing a byte while hashing ends in an error, never a bad seed.
- **Paths:** `..`, absolute paths elsewhere, and a symlink pointing
  outside are all refused. The folder browser can't list outside the
  roots either.
- **Private torrents** never use the DHT or peer exchange (the existing
  test, extended to created torrents).
- Cancelling stops the reading within a second, and nothing is left
  behind.
- UI tests for the dialog's steps and errors, then the screenshot pass.

## Size: medium–large

- The hashing itself is anacrolix's.
- The work is in:
  - the safe folder browser;
  - running it in the background, with progress and cancel;
  - seeding without a second read, done safely;
  - a new dialog with no mockup to follow.
- Roughly M4's size.

## Build order

1. Engine and service: the build, the queue, seeding without a
   second check, and the path rules, each with tests.
2. The API and its tests.
3. The dialog, the folder browser, and the status bar note.
4. A screenshot pass and the docs (README, CHANGELOG, `CLAUDE.md`,
   `PLAN.md`). Then a check with a real folder on a server's network share:
   create a private torrent, download its `.torrent`, and it seeds.

## Recommendations (still Dan's to confirm)

1. **Files that can be shared:** only inside the download and category
   folders, not anywhere Umbra's container can read. The web UI may be
   public behind single sign-on, so a signed-in browser shouldn't be able
   to read or share anything else.
2. **Hidden files** (names starting with `.`, such as `.DS_Store` and
   `._*` from Macs): left out. They're never wanted in a torrent.
3. **"Start seeding"** ticked by default: making a torrent is nearly
   always for sharing it from here.
