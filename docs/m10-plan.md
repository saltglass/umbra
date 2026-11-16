# M10 · Saving files to your computer (medium)

Plan, 2026-11-09 (Dan's idea; the zip included and on by default, his
choices). **Built 2026-11-09**, steps 1 to 3 and the docs; step 4's
check on a real server is still to come. Where the build differs from
this plan:

- **Called "Save to this computer"**, not "Download files": in a torrent
  client, "download" already means something else. The setting is
  "Save files to a computer", in a Files section of Settings → Security.
- **Asking first:** each button asks the server with `?check=true`
  (every check, nothing sent; it answers the name, size and whether
  it's a zip). A refusal is then a toast; a plain link would have left
  the page for the server's JSON error.
- **The note about big zips** is a toast as the download starts (a zip
  of 4 GB or more), rather than a line under the action: a menu item has
  no room for one.
- **Where it is:** the torrent's menu (right-click on the desktop, ⋯ on
  the phone; the detail panel has no menu of its own) and the Files
  tab's rows. Torrents one at a time: the menu item is off with several
  selected.
- **Checked by hand in the demo:** a 298 MB torrent of two files as a
  zip, its stated size exactly what arrived, `unzip -t` clean and
  macOS's `ditto` opened it.

Umbra often runs in a container on another machine, and the files it
downloads stay there. M8 brought files *in* from the browser; this takes
them *out*: a finished file, or a whole finished torrent as a zip,
downloaded from the web page to the computer or phone in front of you.
No file share, SFTP or `docker cp` needed. qBittorrent can't do this.

## What the person sees

1. **The Files tab** (and the phone's file list): each file that's
   complete has a download button at the end of its row. One click, and
   the browser downloads it with its own name. A file still downloading,
   or skipped, has none.
2. **"Download files"** in the torrent's actions (the detail panel's
   menu, the right-click menu and the phone's detail), once every file
   that wasn't skipped is complete:
   - a torrent of **one file** downloads that file;
   - a torrent of **several** downloads `<name>.zip`, with the torrent's
     folder inside it, as it is on the server (skipped files left out).
3. **Big downloads:** a single file resumes after a dropped connection
   (the browser does that itself). A zip can't: a drop means starting it
   again. So for a zip over 4 GB, a short note under the action says so
   and points to the Files tab for one file at a time.
4. **Settings → Security → "File downloads"**: on by default. Off, the
   buttons are gone and the server refuses (for someone who'd rather the
   web page never hand files out).

## How it behaves

- **Only signed in** to the native API: the web session, the API key
  (so `curl` works for scripts), or the bypass list, the same as every
  other `/api/v1` call. Never through the qBittorrent API or its app
  password.
- **Only the torrent's own files.** The request names a torrent and a
  file *number*, never a path. The engine turns that into a path with the
  same check removal uses (`inside`: in the torrent's folder, no `..`),
  then refuses a file that is (or lies under) a link leading outside that
  folder. Nothing else on the server can be reached.
- **Only complete files:** every piece of the file checked good (the
  Files tab's `done == size`). A torrent that's moving, being checked, or
  whose files are missing is refused with a plain message.
- **Never shown, always saved.** Every answer is an attachment
  (`Content-Disposition: attachment`, the name in UTF-8),
  `Content-Type: application/octet-stream`, `X-Content-Type-Options:
  nosniff` and `Content-Security-Policy: sandbox`. A torrent's `.html`
  or `.svg` file can never run as a page on Umbra's own address (which
  would let it act as the signed-in person).
- **One file** is served by Go's `http.ServeContent`: the size up front
  (a real progress bar and time left), and ranges, so a browser or a
  download manager carries on after a drop.
- **The zip** is made while it's sent, nothing written to disk:
  - files *stored*, not compressed (video and archives don't shrink, and
    compressing would cost the server's CPU for nothing);
  - zip64 when needed (files over 4 GB, or a zip over 4 GB), which every
    current system opens;
  - its **exact size worked out first**, from the file list, so the
    browser shows progress and time left. A test checks that sum against
    the zip actually written;
  - no ranges, so no resuming (the note above);
  - if a file changes size while it's sent (it shouldn't, as it's
    complete), the download stops with an error rather than sending a
    broken zip.
- **Reading from disk directly**, not through anacrolix: the engine only
  answers "which path, and is it complete". A download doesn't count
  against the speed limits, and it doesn't use the VPN: it goes out
  through the web connection, like the page itself, since it's you
  fetching your own files, not torrent traffic.
- **No time limit cuts it off:** Umbra's web server has no write timeout
  (checked 2026-11-08), and Traefik sets none by default. The step 5
  check confirms it through the real reverse proxy.
- **Logged:** each download start, with the torrent, the file (or "zip"),
  and the client's address, at info level, so a public instance shows
  who took what. Not in the Logs page's failures list.
- **Several at once** are fine; each is one disk read at the speed the
  connection takes it. No limit on how many, in this milestone.

## API (native, `/api/v1`)

- `GET /torrents/{hash}/files/{index}/data`: one file (ranges).
- `GET /torrents/{hash}/data`: the whole torrent, its one file or a
  zip.
- Both `404` for no such torrent or file, `409` (with the reason in
  words) for not complete, moving, checking or missing, `403` with
  "File downloads are turned off in Settings → Security".
- `Security` gains `fileDownloads` (bool). Stored as its opposite
  (`fileDownloadsOff`) so that the settings saved before M10, without it,
  read as on.

## Tests

- **Engine:** the path for a complete file; refused when incomplete,
  skipped, moving or missing; a torrent's file under a link leading out
  of its folder is refused; `../` in a torrent's file names never
  escapes (made-up torrents with hostile names).
- **API:**
  - a file downloads whole, and with a range;
  - the headers above, for an `.html` file too;
  - signed out → `401`; the app password → `401`; the API key works;
  - turned off → `403`;
  - each `409` case, in words.
- **Zip:**
  - the size worked out equals the bytes sent, for: an empty file, a
    unicode name, nested folders, skipped files left out, and files over
    4 GB (sparse files, so the test writes nothing real);
  - the zip opens with Go's reader and every file matches;
  - on the Mac, `unzip -t` and `ditto` open a sample.
- **Web:** the buttons show for complete files only; hidden when turned
  off; the note for a zip over 4 GB.

## Size: medium

The single-file part is small. The zip and its exact size, the
safety checks (links, headers), the setting and the UI on desktop and
phone make it medium. Much smaller than M8: no uploads, no staging, no
background jobs.

## Build order

1. **Engine:** `FileForDownload(hash, index)` and
   `FilesForDownload(hash)`, with their tests.
2. **API and zip:** the two routes, the zip writer and its size,
   the setting; tests.
3. **Web UI:** the Files tab's buttons, "Download files", the phone,
   Settings → Security; tests; screenshots dark and light, desktop and
   phone.
4. **Docs and a real check on a real server:** README, CHANGELOG; through
   the public address, a big single file dropped part way (it carries
   on), a zip of a season pack that opens on the Mac, and the setting
   turned off and on again.

## Recommendations (to confirm or change)

- Zip **without compression** (above), rather than offering a choice.
- A torrent's zip only once it's **all done** (skipped files aside);
  single files as soon as each is. Rather than zipping "whatever has
  finished so far", which is easy to mistake for the whole thing.
- No download limits per person or per hour: there's one account, and
  it's yours.
