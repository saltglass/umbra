# Changelog

What changed in each version of Umbra, newest first.

## Unreleased

- **For the desktop app: its own version of the page.** In
  umbra-desktop's window, a new install first asks for a VPN config or
  "Start without VPN" (or lets you look around, with every torrent still
  held). Settings → Security, "Sign out" and the sign-in page aren't
  shown there: the app signs itself in. Folder boxes get a "Browse"
  button with the system's own window, "Show in folder" takes the place of
  "Save to this computer", and Create torrent shares any file or folder on
  the computer from where it is. The browser's right-click menu (except in
  text boxes) and its reload, print and back shortcuts are off. Nothing
  changes in a browser.
- **Fixed: Create torrent said "Gone" after an upload.** A torrent made from
  uploaded files was made and seeding, but the dialog said it wasn't being
  made any more. It now shows the finished torrent and its .torrent file.
- **Fixed: the top bar in a narrow window.** Speeds wrapped onto two lines
  and buttons were squashed below about 1000 pixels. Now the filter box
  gives way, then the VPN's address, then the name beside the logo.
- **New in the API:** `GET /torrents/{hash}/location` says where a torrent,
  or one file of it, is on disk.
- **For the desktop app: signing its window in.** Umbra run as a helper
  by umbra-desktop (Windows and Linux; in development) can now sign the
  app's window in without an account. With `UMBRA_LAUNCH_TOKEN` set, the
  app asks `POST /api/v1/auth/desktop-ticket` (the launch token in the
  header) for a ticket, good once for 30 seconds, and the window opens
  `/desktop/start?ticket=...`, which signs it in and redirects to Umbra.
  The session lives in memory only, ends when Umbra stops or on sign-out,
  and never reaches the qBittorrent API. Without a launch token neither
  route exists, and tickets are hidden in the logs.
- **Changed, only while `UMBRA_LAUNCH_TOKEN` is set:** the bypass list is
  ignored (in both APIs), and a request whose `Host` header isn't
  `127.0.0.1` or `localhost` with Umbra's own port is refused (421), so a
  web page can't reach the helper by DNS rebinding. Normal installs are
  unaffected.
- **For development:** `just demo`'s tool (`tools/demo`) takes `-token`
  (or `UMBRA_DEMO_TOKEN`) so it can drive an Umbra that an app started as
  its helper. `just build-desktop <os> <arch>` builds the helper for
  macOS (Apple silicon), Windows or Linux (`just build-mac` stays), and
  `just test-windows` checks that Umbra and its tests compile for Windows.
  The demo also chooses "Start without VPN" by itself when Umbra is held
  for want of one, but only if Umbra is kept on this computer
  (`UMBRA_LOOPBACK_ONLY`), which `GET /api/v1/system/status` now says
  (`loopbackOnly`, sent only when true).
- **A newer torrent library.** Umbra's engine, anacrolix/torrent, moves
  from v1.61.0 to its development version of 2026-11-25 (commit
  `86c739b7`, after v1.63.0). It fixes crashes and resource exhaustion that
  malicious peers, trackers and crafted torrents could cause (six security
  advisories), and uses less memory per torrent. Eight of the eleven fixes
  Umbra carried in its own copy are now the library's own.
- **Changed: HTTPS trackers' certificates are checked.** A tracker with an
  invalid or self-signed certificate now fails, with its error in the
  Trackers tab. Before, any certificate was accepted.
- **Changed: no tracker is asked for peers more than once a minute**,
  whatever it asks for; one that keeps failing is asked less and less
  often, up to every 30 minutes. Reannounce still asks at once.
- **Changed: a torrent whose files would clash on disk is refused** (two
  files at one path, or a file where another needs a folder), and so is
  one whose files, already on disk, lead through a link out of its
  folder. An empty file already there is left as it is. A download or
  category folder that is itself a link still works.
- **Fixed: a paused, queued or rotated-out torrent that runs again dials
  the peers it had** at once. Before, it waited for its tracker's next
  answer, which for a private torrent could be half an hour or more.
- **Fixed: a download that stops receiving dials its peers again** when
  Umbra reconnects it (after 2 minutes with nothing arriving). Before, the
  reconnect dropped them, and a private torrent with one seeder waited
  for its tracker's next answer.
- **Fixed (qBittorrent API):** `torrents/files` gives the first file's
  `is_seed` when it's false too, as qBittorrent does; it was left out.
- Peers and trackers see the torrent library's real version; they were
  told v1.61.0.
- Dependencies brought up to date.

## 0.4.0 (2026-11-15)

- **For the Mac app.** Four opt-in environment variables let the native
  Mac app (a separate project) run Umbra as a helper: `UMBRA_LISTEN`
  (listen on e.g. `127.0.0.1:0`), `UMBRA_ADDR_FILE` (where to write the
  address it got), `UMBRA_LAUNCH_TOKEN` (the app signs in with a token,
  loopback only, never the qBittorrent API) and `UMBRA_EXIT_WITH_PARENT`
  (quit when the app dies). Unset, nothing changes. Umbra now starts
  its torrent engine before it answers anyone (waiting at most 10
  seconds), so the first requests no longer get "the torrent engine
  isn't running"; the address file is written once it's ready. Releases also
  include a macOS (Apple silicon) binary, `umbra-<version>-darwin-arm64.tar.gz`.
- **For the Mac app: nothing goes out before a VPN is set up.** With
  `UMBRA_HOLD_UNTIL_VPN=true` (opt-in; unset, nothing changes), an
  install with no VPN that has never chosen "Start without VPN" starts
  with every torrent held: no peer port, no DHT, no trackers, and a
  torrent added by its web address isn't fetched (it says why). Adding a
  VPN releases it, and so does "Start without VPN", which is now
  remembered so the next launch doesn't hold again. The page says "Held:
  no VPN yet" for this, not "VPN removed".
- **API:** `GET /api/v1/vpn` gains `heldReason` and the live totals
  (`/api/v1/transfer`) gain `vpnHeldReason`, sent only while held:
  `vpnRemoved` (the last VPN was removed), `noVpnYet` (none set up yet,
  under `UMBRA_HOLD_UNTIL_VPN`) or `vpnUnusable` (the saved VPN can't be
  read or used). Older clients can ignore them.
- **Fixed: while torrents were held, adding one by its web address
  fetched the `.torrent` file over your own connection**, from the Add
  dialog or an app like Radarr. That happened after removing the last VPN,
  and even with a VPN saved whose config couldn't be read or used. A held
  Umbra now fetches nothing and says what to do: add a VPN or start
  without one, or fix the saved VPN in Settings → VPN. Apps are told the
  add failed.
- **Fixed:** a saved VPN that can't be used was shown as "Held: VPN
  removed" with a "Start without VPN" button that did nothing. It now
  says "Held: VPN can't be used" and points to Settings → VPN.
- **Create torrents.** "Create torrent…" (beside Add) makes a `.torrent`
  from a file or folder in the download or category folders, or from
  one uploaded from your browser to one of them. Uploads go in 8 MB
  pieces and carry on after a dropped connection, a reload or a restart.
  Trackers, private, comment, source and piece size; "Download .torrent";
  with "Start seeding" it's added to the list and seeds at once, without
  reading the files again. See the README.
- **Save files to your computer.** A finished file from the Files tab
  (it resumes after a dropped connection), or a whole torrent from its
  menu: its one file, or a zip of its files, not compressed, its size
  known from the start. Only signed in, only a torrent's own files,
  always saved rather than opened. On to start with; Settings → Security
  turns it off. See the README.
- **API:** `GET /api/v1/folders`, `/api/v1/creations` and
  `/api/v1/uploads`; the live-update stream also sends `creations`.
  `GET /api/v1/torrents/{hash}/data` and
  `/api/v1/torrents/{hash}/files/{index}/data` (with `?check=true` to
  ask first); Security settings gain `fileDownloads`.
- **Fixed: a torrent with an empty file inside a piece never finished.**
  It stayed at "downloading" with every file on disk (the piece with the
  empty file couldn't be read). Such torrents now check and seed.
- **Fixed: a torrent removed with its files kept their disk space**
  until Umbra restarted (the files stayed open; on a network share they
  showed up as hidden `.nfs` files). Paused and moved torrents no longer
  keep their files open either.
- **Fixed:** a finished torrent with files left out was called "Files
  missing" and stopped when a left-out file wasn't there.
- **Fixed:** a move that failed part way left the files split between
  the two folders; the files already moved are now put back.
- **Fixed:** a torrent removed while a backup was made stayed in the
  backup without its `.torrent` file, and couldn't run once restored.
- **Fixed:** opening the list in one browser could hide a change from
  another browser already open until something else changed.

## 0.3.0 (2026-11-05)

- **Saved VPNs.** Settings → VPN keeps several WireGuard files, each
  with its own name and forwarded port; "Use this one" switches between
  them. Your current VPN becomes the first saved one, with its port.
- **Switch when down** (off to start with): when the VPN in use has been
  down for a set time (5 minutes to start with), Umbra moves to the next
  saved VPN, going round the list until one connects, and emails you
  (Settings → Notifications' VPN setting). It never leaves the VPN.
- **API:** `PUT /api/v1/vpn/config`, `DELETE /api/v1/vpn/config` and
  `PUT /api/v1/vpn/port-forwarding` are replaced by `/api/v1/vpn/configs`
  (add, edit, remove, use), `/api/v1/vpn/order` and
  `/api/v1/vpn/failover`. The qBittorrent API is unchanged.
- **Stalled downloads recover sooner.** When a download stops receiving
  data, Umbra reconnects its peers, as before. If that doesn't help, it
  tries once more a minute later instead of waiting 5 minutes; and a
  download that stalls again after recovering is reconnected straight away.
- **Going back to 0.2.0** keeps the VPN in use, with its port. The other
  saved VPNs come back on upgrading again, unless you change Settings →
  VPN while on 0.2.0.

## 0.2.0 (2026-11-04)

- **One look.** The Classic look (near-black violet with a violet-to-cyan
  gradient) is gone, and so is the choice of look in Settings →
  Appearance: Umbra is paper and ink, light or dark, with your own accent
  colour, fonts and corners. Someone who had chosen Classic gets the
  default fonts and corners; a chosen accent colour stays.
- **The logo follows your accent colour,** light or dark. The browser
  tab's icon keeps the original colours.
- **On a phone, the menu button is on the left,** the side the menu
  opens from.

## 0.1.0 (2026-11-03)

The first release.

- **Torrents:** add from a .torrent file, a magnet link or a web address
  (drop or paste anywhere on the page); download and seed; queueing;
  categories, each with its folder, and tags; choosing files and their
  priority; moving files while seeding; a folder for unfinished
  downloads; recheck; editing trackers; "Files missing" when a finished
  torrent's files are moved or deleted outside Umbra.
- **Limits:** download and upload limits shared fairly between torrents,
  per torrent and per category; slow mode, by hand or on a schedule; seed
  goals (ratio, seeding time, time with nothing uploaded) that stop a
  torrent, never remove it; downloads wait while the disk is nearly full.
- **VPN:** WireGuard built in, with a kill switch (every torrent stops
  while the tunnel is down), the address peers see in the top bar, and a
  port forwarded by the VPN provider (AirVPN and others).
- **The web app:** a live torrent list with filters, search, chosen
  columns and bulk actions; details of each torrent (trackers, peers,
  files); the settings; the log; the version under the logo; works on
  a phone.
- **Appearance:** two looks, Paper (the default) and Classic, each light
  or dark; your own accent colour (kept readable automatically), fonts
  for the interface, headings and numbers, and corner style
  (Settings → Appearance). Fonts are bundled: the browser asks no
  outside service for anything.
- **Sign-in:** an account with a password, single sign-on with OpenID
  Connect (tested with Authentik), an API key, addresses that need no
  sign-in, trusted reverse proxies, and `umbra reset-auth`.
- **qBittorrent's API** (as qBittorrent 5.3 speaks it), for Radarr,
  Sonarr, Prowlarr, autobrr, cross-seed and dashboards, with an app
  password of its own.
- **Email notifications**, a **watch folder** for .torrent and .magnet
  files, and **backups** (System → Backup, `umbra restore`).
- Switching from qBittorrent by hand: files already on disk are checked,
  not downloaded again (README → "Switching from qBittorrent").
