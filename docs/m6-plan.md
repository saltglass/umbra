# M6 plan: rounding out for the first release

Written 2026-11-01, after M5. Dan decided the same day that **Umbra won't
import from qBittorrent**: someone switching does it by hand, and the
README says how. What was M7, "Rounding out", becomes M6. Dan answered
the questions the same day:

1. Notifications: **email only**.
2. **A watch folder now**: Umbra is meant to stand alone and be widely
   usable, not only behind Radarr and Sonarr.
3. **No nightly backups**: a BitTorrent client doesn't need them. A button
   to make one by hand is enough.
4. After M6, **Umbra is deployed locally for testing** (the move onto
   Dan's server comes after that).

Umbra already does everything Dan uses qBittorrent for. M6 adds what a
client you leave running for months needs (hearing when something goes
wrong, a backup to keep), a watch folder for people without Radarr and
Sonarr, checks and writes down the switch from qBittorrent, and gets the
README ready for strangers.

**Size: medium.** Five small-to-medium pieces with nothing new in the
engine; notifications and the watch folder are the biggest, since they
touch settings, the UI and (for email) the network rules.

## Steps

### 1. Switching from qBittorrent by hand (small)

The switch needs no import code because Umbra already recognises files
that are on disk: a torrent added with its folder pointing at finished
files has its pieces checked, then seeds, downloading nothing. Nothing
pins this yet, so:

- **A test:** a torrent added over its complete files reaches 100% and
  seeds having downloaded nothing; over half its files, it downloads
  only the other half.
- **README → "Switching from qBittorrent":** copy the `.torrent` files
  out of qBittorrent's `BT_backup` folder, add them in Umbra with the
  same folder (one category per folder makes this quick), let Umbra check
  them, then point the apps at Umbra (the section that's already there).
  What doesn't come across: ratios and seed times start at zero, tags
  and categories are set again, and private trackers count from Umbra's
  first announce. Both clients must never seed the same files at once.
- **Checked in the dev stack:** one of its qBittorrent torrents switched
  to Umbra by following the README word for word.

*Done 2026-11-01.* The test found a bug: a torrent removed with its files
kept, then added again (even into another folder), was taken as complete
without looking, its pieces still marked good from before. Now every
removal forgets them, and Add checks any files already in the folder
(Checking, as Recheck does) before the torrent runs, skipping the
incomplete folder so they're found where they are (b327631). In the dev
stack, qBittorrent's "Bonanza.S01" moved to Umbra as the README says:
Checking, then Seeding in `/downloads` with nothing downloaded; removed
and added again, the same.

### 2. Email notifications (medium)

Today Umbra tells you a download finished only with a browser
notification, while the page is open. A client on a server needs to
reach you when nobody is looking.

- **Settings → Notifications** (a new page, built in the style of the
  others, since the design doesn't draw one): email through a mail
  service you already have (server, port, username, password, from, to),
  and **"Send a test email"**. Umbra sends; it runs no mail server.
- **What sends one**, each a checkbox: a download finished (on by
  default); a torrent hit an error or its files went missing (on); the
  VPN has been down for 5 minutes, and when it's back (on); the disk
  dropped below the warning level (on). Errors and the VPN are sent once
  per episode, never every few seconds while it lasts.
- **Network rules:** email goes out over the normal network, like the
  web UI, never through the torrent engine's VPN. The mail password is
  stored sealed and never appears in an API answer or log line.
  `UMBRA_LOOPBACK_ONLY` stops it reaching anything beyond 127.0.0.1, so
  development can't email anyone.
- **Tests** against a fake mail server on loopback: each event sends
  once, with the torrent's name; a failure to send is logged and retried
  a few times but never holds up a torrent; the password stays out of
  answers and logs.

*Done 2026-11-01.* As above, in `internal/notify` (the mail sender, and
the watcher that looks every 5 seconds) and Settings → Notifications.
Also emailed under "a torrent has a problem": every torrent stopped for a
minute by something other than the VPN (another program on the peer
port). Torrents whose files were found on disk downloaded nothing, so
they aren't "finished" (switching from qBittorrent would otherwise send
hundreds). A failed email is tried again after 1 and 5 minutes. Uses
`net/smtp` from the standard library; no new dependency. Checked in the
dev stack: the page in dark, light and at phone width, and "Send" with a
server that can't be reached shows why on the page.

### 3. A watch folder (medium)

For people who save `.torrent` files from a browser or a tool that only
writes files ("blackhole" setups), not an app that talks to the API.

- **Settings → Downloads, "Watch folder"** (empty is off). Any `.torrent`
  file put there is added and started, as if added in the Add dialog
  with the default folder. A `.magnet` file (a text file holding a
  magnet link, as Sonarr's and Radarr's "Torrent Blackhole" write) is
  added too.
- **Categories by subfolder:** a file in `<watch folder>/movies/` gets the
  category "movies" if it exists, and so its folder. Other subfolders are
  ignored.
- **What happens to the file:** once added, it's renamed `….added`; one
  that can't be added (not a torrent, a duplicate) is renamed `….failed`
  and the reason goes to the Logs page. Nothing is deleted, and nothing
  is added twice.
- **Looked at every 5 seconds**, not with file-change events: those don't
  work on network folders (NFS, SMB), where a watch folder often is, and
  this needs no new dependency. A file still being written is left until
  its size stops changing.
- **In the container** the folder has to be mounted; the README shows it.
- **Tests:** a dropped torrent and magnet are added and renamed; a
  subfolder sets the category; a bad file becomes `.failed` with a log
  line; a half-written file waits; a duplicate isn't added twice; with
  the setting empty, nothing is looked at.

*Done 2026-11-01.* As above (`internal/torrents/watch.go`, Settings →
Downloads → "Watch folder"). It can't be a folder torrents download into:
some torrents hold `.torrent` files of their own. A file is read once it
looks the same on two looks 5 seconds apart. At shutdown the watcher
finishes the file it's adding before the engine closes. Checked in the
dev stack: one of qBittorrent's `.torrent` files dropped into
`watch/tv-sonarr/` was added with that category and started, and a junk
file became `junk.torrent.failed`.

### 4. A backup by hand (small)

Losing the data folder means losing every torrent's record, the
settings, accounts and app password. The files on disk survive, but
putting hundreds of torrents back by hand is a day's work. No schedule
(Dan, 2026-11-01): a button.

- **Settings → System, "Download a backup":** one file holding the
  settings database, the engine's torrent records and piece database,
  and the `.torrent` files, taken safely while running (SQLite's and
  bbolt's own copies). The stored passwords inside stay sealed.
- **`umbra restore <file>`** puts it back into an empty data folder (it
  refuses one already in use). The README says to keep the secret key
  with it if `UMBRA_SECRET_KEY` isn't set: without it the stored
  passwords can't be read.
- **Tests:** a backup taken while torrents run restores into a fresh
  Umbra with the same torrents, categories, settings and app password,
  and nothing downloads again; restore refuses a folder in use; the
  button needs a signed-in user (not the app password or bypass list
  alone, since the file holds the accounts).

*Done 2026-11-01.* As above, with the page under System → Backup (next
to Logs) rather than Settings → System, which doesn't exist. The engine's
part is written as JSON (its records, and each torrent's good pieces as
a bitfield) rather than as copies of its databases, so it's taken safely
while torrents run without changing anacrolix. The secret key isn't in
the backup, as planned; `umbra restore` says whether the key in place
opens the stored passwords, and never makes a new one. Checked in the
dev stack: a backup downloaded from the page, and one fetched with curl
restored into scratch folders (10 torrents; "the secret key matches"
with the stack's key, a warning without it, refused over a restored
folder).

### 5. The README, for the public release (small)

Rewritten for someone who's never heard of Umbra: what it is and isn't,
a Docker Compose example, the data folder and its owner, behind a
reverse proxy (trusted proxies, the URL base), single sign-on with
Authentik, the VPN (already written), the apps (already written), the
watch folder, switching from qBittorrent, backups, upgrading, and
getting help. A
short `CHANGELOG.md` starts at 0.1.0. Publishing it to GitHub and the
image to ghcr.io is a separate decision, not part of M6.

*Done 2026-11-01.* The README now starts with what Umbra is and isn't,
then an install with Docker Compose, peers and ports, a reverse proxy,
single sign-on with Authentik, then the sections already written (VPN,
the apps, switching, watch folder, email, backups), upgrading and getting
help. `CHANGELOG.md` starts at 0.1.0, not released yet.

### 6. Finish (small)

CLAUDE.md, PLAN.md, `just load` once more (the new pieces mustn't move
the memory budget).

*Done 2026-11-01.* `just load` found a bug from step 1: each torrent
added over files on disk started its check at once, so the real-sized
run (100 torrents added together) read the disk a hundred times over and
was killed for memory. Checks now run one torrent at a time, and a
torrent whose pieces are already recorded as good isn't checked again
(bf567a1). Run again, every number matches M4's (Umbra's own memory, 100
real-sized torrents: 102 MB with 25 seeding, 122 MB with all 100, 170 MB
uploading to 4 peers; budget 200 MB). Email and the watch folder run
outside the engine and keep a few bytes per torrent; a backup now writes
the .torrent files one at a time rather than holding them all (8639444).
Results in `tmp/load/`, M4's in `tmp/load-m4/`.

**Checkpoint:**

- In the dev stack, a qBittorrent torrent switched to Umbra by following
  the README, seeding without downloading.
- You get an email when a download finishes and when the VPN goes
  down, sent by a one-off Umbra with no torrents through your real mail
  service (like M5's AirVPN check: DHT and peer
  exchange off, so nothing joins a swarm).
- A `.torrent` dropped into the watch folder shows up in the list.

*Email: passed 2026-11-01.* A one-off Umbra with no torrents (set up kept
to this computer, the DHT and peer exchange turned off, then restarted
normally) sent Dan's test email through a personal mail service (port
587, STARTTLS), and, once "Send emails" was on, the "disk
is nearly full" email from the watcher when the level was raised above
the free space. Its data folder was deleted afterwards. Switching by
hand, the watch folder and a restore passed in the dev stack (steps 1, 3
and 4). Dan read the README: "Looks good". M6 done 2026-11-01.
- A backup downloaded from the button restores into a fresh Umbra,
  showing the same torrents.
- You've read the README as a stranger would.

Then Umbra is deployed locally for testing (Dan, 2026-11-01).
