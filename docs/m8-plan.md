# M8 · Creating torrents (medium–large)

Plan, 2026-11-03; tabled the same day. **Taken up again 2026-11-06**
(Dan), with uploads added: Umbra runs in a container, often on another
machine, so the files to share may be on the person's own computer.
Size now **large**.

**Built 2026-11-07**, steps 1 to 4 and the docs; step 5's check on a
real server is still to come. Where the build differs from this plan:
"Create torrent…" is in a menu beside Add on the desktop and a link in
the Add dialog everywhere (the phone's Add button has no menu); the
Add dialog's link is the phone's way in. The upload is started on the
server before the dialog leaves the details, so a refusal (a name
already taken, no room) shows there. A folder in a category's folder
starts with that category for seeding. Building it found that anacrolix
couldn't read a piece with an empty file inside it, so such torrents
never finished; fixed in the patched copy (change 9).

## What it does

Make a `.torrent` from a file or folder, either one Umbra can already see
or one uploaded from the browser, then seed it straight away and/or
download the `.torrent` to give to a tracker or a friend.

1. **Choose what to share**, one of two ways:
   - **On the server:** a folder browser that starts at the default
     download folder and can go into any category's folder. Choose one
     file or one folder.
   - **Upload** (Dan, 2026-11-06): choose files or a folder from this
     computer, or drop them on the dialog, and where they'll live: the
     default download folder or a category's folder (Dan's choice). They
     stay there, since Umbra seeds from them; the torrent is
     `<that folder>/<name>`.
2. **Fill in the details:**
   - **Trackers:** one per line; a blank line starts a new tier, as
     qBittorrent does.
   - **Private torrent:** on by default when there are trackers; it
     keeps the torrent off the DHT and peer exchange.
   - **Comment.**
   - **Source:** some private trackers ask for this.
   - **Show advanced:** piece size, Automatic by default (anacrolix's
     choice from the total size). Private trackers sometimes set limits.
3. **Make it.** An upload is sent first (see "Uploads"). Then Umbra reads every file once to work out the piece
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

### Uploads (`internal/torrents/upload.go`)

- **Resumable** (Dan, 2026-11-06: now, not later). Each file goes up in
  8 MB chunks, one request each, so the API's 16 MB body cap stands and
  nothing big is ever held in memory. A chunk is taken only at the
  offset where the file's data on disk ends (`409` with the right
  offset otherwise), so a retry can't leave a gap or a doubled piece.
  The dialog retries a dropped chunk by itself, waiting a little longer
  each time.
- **Survives a reload and a restart.** An upload's list of files (names
  and sizes) is saved in its staging folder. The dialog offers to carry
  on an unfinished upload when the person chooses the same files again
  (matched by names and sizes): what's there is kept, the rest is sent.
- **Staging.** Files arrive in `<destination>/.umbra-upload-<id>/`
  (hidden, so the folder browser and the watch folder don't show it).
  Only when every file is whole is the content renamed to
  `<destination>/<name>`; an existing file or folder of that name is
  never overwritten (the upload is refused at the start, and checked
  again at the end). An upload with nothing new for 24 hours is deleted,
  staging and all; so is a cancelled one.
- **Rules.** Only the signed-in web UI (the native API) uploads; the
  qBittorrent API can't. Names are checked like a torrent's own (no
  `..`, no absolute paths, no empty parts); hidden files are refused
  (recommendation 2). An upload that would take the disk below
  Settings → Downloads' "keep free" level is refused before it starts.
  One upload's chunks are written one at a time.

### API (`api/openapi.yaml`)

| Call | What it does |
|---|---|
| `GET /folders?path=` | What's in a folder, inside the allowed roots: folders first, then files with sizes. |
| `POST /creations` | Start one, from a path on the server or a finished upload; answers with an id. |
| `POST /uploads` | Start an upload: destination, name, the files' paths and sizes. Answers with an id. |
| `GET /uploads` | Unfinished uploads, with how much of each file has arrived (to carry one on). |
| `PUT /uploads/{id}/files/{index}?offset=` | One chunk of one file. |
| `DELETE /uploads/{id}` | Cancel one: its staging folder is deleted. |
| `GET /creations` | The list, with progress. Progress also arrives on the live-update stream every second while one runs. |
| `GET /creations/{id}/torrent` | Download the `.torrent`. |
| `DELETE /creations/{id}` | Cancel one, or dismiss a finished one. |

qBittorrent 5's `torrentcreator` API is **not** copied: none of the apps
that talk to Umbra use it (Radarr, Sonarr, Prowlarr, autobrr,
cross-seed). It can come later if a caller turns up.

### Web UI

- **Opening it:** "Create torrent…" opens a new dialog, from a small menu
  on the Add button (desktop) and from the phone's Add button.
- **The dialog has two steps:** the folder browser or the upload, then the details
  with a summary ("12 files, 41.3 GB, 2,644 pieces of 16 MB").
- **While it runs:** the dialog shows progress (the upload, then the
  reading; an upload needs the tab open, and says so), and the status bar notes
  "Creating a torrent: 38%". Clicking the note opens the dialog again.
- **Design:** no mockup covers this. It's built from the existing
  dialog, row and button parts, then checked light and dark, desktop
  and phone.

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
- **Uploads:** a folder uploaded in chunks arrives byte for byte; a
  chunk at the wrong offset is refused with the right one; a dropped
  upload carries on after a restart; bad names, hidden files, a name
  already taken and too little space are refused; an abandoned upload
  is gone after 24 hours; a cancelled one leaves nothing.
- UI tests for the dialog's steps and errors, then the screenshot pass.

## Size: large

- The hashing itself is anacrolix's.
- The work is in:
  - resumable uploads, their staging and clean-up;
  - the safe folder browser;
  - running it in the background, with progress and cancel;
  - seeding without a second read, done safely;
  - a new dialog with no mockup to follow.
- Roughly M4's size, and half again for uploads.

## Build order

1. Engine and service: the build, the queue, seeding without a
   second check, and the path rules, each with tests.
2. Uploads in the service, with tests.
3. The API and its tests.
4. The dialog (both ways in), the folder browser, the upload, and the
   status bar note.
5. A screenshot pass and the docs (README, CHANGELOG, `CLAUDE.md`,
   `PLAN.md`). Then a check with a real folder on a server's network share:
   create a private torrent, download its `.torrent`, and it seeds; and
   a folder uploaded through the public address, with the connection
   dropped part way.

## Recommendations (standing, as Dan didn't change them, 2026-11-06)

1. **Files that can be shared:** only inside the download and category
   folders, not anywhere Umbra's container can read. The web UI may be
   public behind single sign-on, so a signed-in browser shouldn't be able
   to read or share anything else.
2. **Hidden files** (names starting with `.`, such as `.DS_Store` and
   `._*` from Macs): left out. They're never wanted in a torrent.
3. **"Start seeding"** ticked by default: making a torrent is nearly
   always for sharing it from here.
