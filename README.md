# Umbra
> [!NOTE]
> **A note from the author**
>
> Umbra was created with one goal in mind and that was to have a built-in
> VPN so I don't have to deal with other solutions such as Gluetun,
> router configs, etc. As such, it runs well and is essentially feature
> complete.
> 
> I would be delighted if others adopted it, though that is not the goal. I
> valued depth over breadth when directing Claude in its creation, so it will
> never be as robust as QBitTorrent or Deluge, etc. With that said, I do hope
> you try it out and like it.
>
> As for going forward, it will continue to receive security updates, and if
> there's a new feature I would like, I'll add it.

A self-hosted BitTorrent client with a web interface, and a drop-in
replacement for qBittorrent.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/main-dark.png">
  <img src="docs/screenshots/main-light.png" alt="Umbra's torrent list, with filters on the left and the chosen torrent's details below">
</picture>

- **One small program.** A single binary (or a small container image)
  with the web app inside, using about 100 to 200 MB of memory for 100
  torrents.
- **A VPN with a real kill switch, built in.** Give it your provider's
  WireGuard file and every torrent connection goes through the tunnel.
  If the tunnel drops, every torrent stops; nothing falls back to your
  normal connection. The container needs no extra privileges.
- **Safe by default.** It never opens a port on your router (no UPnP),
  never uses the DHT or peer exchange for private torrents, and never
  deletes files without saying so first.
- **Works with your apps.** Radarr, Sonarr, Prowlarr, autobrr,
  cross-seed and dashboards talk to it as if it were qBittorrent.
- **A web app that works on a phone too.** See below.

The current release is 0.4.0 ([CHANGELOG.md](CHANGELOG.md)). Images for
amd64 and arm64 are at `ghcr.io/saltglass/umbra`. Its qBittorrent API is
tested against a real qBittorrent's recorded traffic.

## What it does

- **Adding torrents:** a `.torrent` file, a magnet link or a web
  address; drop or paste one anywhere on the page. A magnet link's files
  show before anything downloads, and you can leave files out.
- **The list:** live updates, sorting, search, filters by status,
  category and tag, columns you choose (saved to your account), and
  actions on many torrents at once. Each torrent's progress is a line
  under its name.
- **Each torrent's details:** its trackers (edit, add, reannounce), its
  peers, and its files, each with a priority or left out.
- **Categories and tags.** Each category has its own folder. Files can
  be moved while seeding; a folder for unfinished downloads is optional.
- **Speed limits** shared fairly between torrents, and set per torrent
  or per category; **slow mode**, by hand or on a schedule.
- **Seed goals:** a ratio, a seeding time, or a time with nothing
  uploaded. At a goal a torrent stops; it's never removed.
- **Queueing**, and downloads wait while the disk is nearly full.
- **Problems in plain words:** a tracker that no longer knows a torrent,
  a folder Umbra can't write to, or files that went missing ("Files
  missing", with "Download again" and "Remove").
- **Sign-in:** an account with a password, single sign-on with OpenID
  Connect (tested with Authentik), an API key, addresses that need no
  sign-in, and trusted reverse proxies.
- **Creating torrents** from a file or folder on the server, or one
  uploaded from your browser (an upload carries on after a dropped
  connection); it seeds straight away, without reading the files twice.
- **Saving files to your computer** from the web page: a finished file
  (it resumes after a dropped connection), or a whole torrent as a zip.
- **Email notifications**, a **watch folder** for `.torrent` and
  `.magnet` files, **backups** made with one button, and the **log** in
  the app.
- **Appearance:** light or dark, your own accent colour (kept readable
  automatically), fonts for the interface, headings and numbers, and
  corner style. The fonts come with
  Umbra, so the browser asks no outside service for anything.

Umbra has one account. It doesn't search indexers, manage a media
library, or stream and play files: those are other apps' jobs (Prowlarr,
Radarr and Sonarr, Jellyfin or Emby).

| | |
|---|---|
| ![A torrent's files, dark, with a blue accent](docs/screenshots/files-dark.png) | ![Settings → Appearance: theme, accent colour and fonts](docs/screenshots/appearance.png) |
| A torrent's files, each with a priority (dark, with a blue accent chosen) | Settings → Appearance |

<p>
  <img src="docs/screenshots/phone-list.png" width="260" alt="The phone's list: filter chips and a card per torrent">
  &nbsp;
  <img src="docs/screenshots/phone-detail.png" width="260" alt="A torrent on the phone: progress, actions and its details">
</p>

On a phone, the list becomes cards and a torrent opens full screen.

## Install

With Docker Compose:

```yaml
services:
  umbra:
    image: ghcr.io/saltglass/umbra:latest
    container_name: umbra
    restart: unless-stopped
    ports:
      - "7979:7979"          # the web app
      - "6881:6881"          # peers (TCP and UDP); leave both out behind Umbra's VPN
      - "6881:6881/udp"
    environment:
      UMBRA_SECRET_KEY: "a long random string you keep somewhere safe"
    volumes:
      - umbra-config:/config  # Umbra's own data
      - /srv/downloads:/downloads

volumes:
  umbra-config:
```

Without Docker, each [release](https://github.com/saltglass/umbra/releases)
has a Linux binary for amd64 and arm64 with the web app inside: run
`./umbra serve` (data in `./data` unless `UMBRA_DATA_DIR` says otherwise).

Start it, open http://localhost:7979 and create your account. Then, in
Settings → Downloads, set the download folder to `/downloads` (as the
container sees it).

- **The data folder** (`/config`) holds the settings database, the
  torrent list and the secret key if you don't set one. A named volume,
  as above, just works. A folder from the host (a bind mount) keeps its
  owner: make it writable by the user the container runs as (65532 by
  default), or set `user:` to the folder's owner. Umbra stops at start
  with a plain message if it can't write there.
- **`UMBRA_SECRET_KEY`** encrypts the passwords Umbra stores (the app
  password, the VPN config, the mail password). Without it, Umbra makes
  one in the data folder; either way, keep a copy, or a restored backup
  can't read them.
- **Downloads** go to any folder you mount. Apps like Radarr must see
  them at the same path, or set a remote path mapping.
- The image is for amd64 and arm64 Linux, and runs on CPUs without AVX2
  (common in virtual machines). It checks its own health
  (`umbra healthcheck`); no curl needed.

Environment variables (everything else is set in the web app):

| Variable | Default | What it does |
|---|---|---|
| `UMBRA_DATA_DIR` | `/config` in the image, `./data` otherwise | Database, secret key and the engine's records |
| `UMBRA_PORT` | `7979` | Web port |
| `UMBRA_URL_BASE` | empty | Serve under a path such as `/umbra` |
| `UMBRA_SECRET_KEY` | generated in the data folder | Encrypts stored credentials; keep it safe |
| `UMBRA_RESET_AUTH` | `false` | `true` turns password sign-in back on at startup |

Five more exist for the desktop apps that embed Umbra as a helper process
(the Mac app, and umbra-desktop for Windows and Linux, in development) and
do nothing unless set; normal installs don't need them:

| Variable | What it does |
|---|---|
| `UMBRA_LISTEN` | `host:port` to listen on, e.g. `127.0.0.1:0` (port 0 picks a free one). Unset: every interface on `UMBRA_PORT` |
| `UMBRA_ADDR_FILE` | File Umbra writes its actual listening address to once it's ready: answering, with the torrent engine started (or the reason it couldn't start known and shown). Umbra waits at most 10 seconds for the engine before answering anyway |
| `UMBRA_LAUNCH_TOKEN` | Random token (32+ characters); a request with the `X-Umbra-Launch-Token` header is the owner, no sign-in. Only with a loopback `UMBRA_LISTEN` and only from loopback connections; never works on the qBittorrent API. While it is set, the bypass list is ignored and a request whose `Host` header isn't `127.0.0.1` or `localhost` with Umbra's port is refused (421), so a web page can't reach Umbra by DNS rebinding |
| `UMBRA_EXIT_WITH_PARENT` | `true` shuts Umbra down cleanly when standard input closes (the app that started it has died) |
| `UMBRA_HOLD_UNTIL_VPN` | `true`: while no VPN is saved and nobody has ever chosen "Start without VPN", every torrent is held and nothing touches the network (no peer port, no DHT, no trackers, no fetching a `.torrent` from a web address); the web app works, so a VPN can be added. Adding a VPN releases it; so does "Start without VPN", and that choice is remembered, so later launches don't hold again. An install that already has a VPN, or made that choice, is unaffected. Unset: a new install runs on your own connection until you add a VPN, as always |

Locked out? `umbra reset-auth` (in Docker: `docker exec umbra /umbra reset-auth`)
turns password sign-in back on and prints a new password.

Without Docker: `just build` makes `bin/umbra`, one file with the web app
inside; run `bin/umbra serve`.

## Peers and ports

Peers connect to the peer port, 6881 by default (Settings → Connection),
over TCP and UDP. Umbra never opens it on your router: for peers to
connect in, forward it there yourself. Without that, Umbra still
downloads and seeds by connecting out, just to fewer peers. Behind
Umbra's VPN the port isn't used at all (see below).

The DHT and peer exchange find more peers for public torrents (both on
by default, in Settings → Connection). Private torrents never use them,
whatever the setting says, as private trackers require.

## Behind a reverse proxy

Point the proxy at Umbra's web port; set `UMBRA_URL_BASE` if it serves
Umbra under a path such as `/umbra`.

- **Settings → Security → "Trusted reverse proxies":** add the proxy's
  address, so Umbra believes the address it forwards (`X-Forwarded-For`)
  and knows the connection is HTTPS. Requests through anything else
  can't claim another address.
- **Don't add the proxy to "No sign-in needed from"**: every request
  through it comes from its address, so that would let everyone in.
- **Uploads** (Create torrent) send up to 8 MB per request. nginx refuses
  more than 1 MB unless told otherwise: set `client_max_body_size 10m;`
  for Umbra. Traefik and Caddy need nothing.
- **Saving files to your computer** sends a file of many GB in one
  request. Umbra puts no time limit on it, and neither do Traefik and
  Caddy by default. nginx copies a big answer to its own disk first
  (up to 1 GB); `proxy_max_temp_file_size 0;` for Umbra stops that.
- **Live updates** use Server-Sent Events. Umbra asks proxies not to
  buffer them (`X-Accel-Buffering: no`, which nginx honours); Traefik and
  Caddy need nothing. If the list only updates when you reload the page,
  turn off response buffering for `/api/v1/events`.

## Single sign-on

Umbra can sign you in through an identity provider with OpenID Connect.
It's tested with Authentik:

1. In Authentik, create an **OAuth2/OpenID provider** and an application
   for it. Its redirect URI is the "Redirect address" shown in Umbra's
   Settings → Security → Single sign-on. A confidential client (with a
   secret) or a public one (no secret; Umbra always uses PKCE) both
   work.
2. In Umbra, enter the provider's **issuer** exactly as Authentik shows
   it (it ends in a slash: `https://auth.example.com/application/o/umbra/`),
   the client ID, and the client secret if there is one. Optionally, a
   **required group**: only people in that group get in (from the
   `groups` claim Authentik sends).
3. Turn on "Use single sign-on", then press **"Link single sign-on"**
   while signed in with your password. That ties your Authentik account
   to your Umbra account; anyone else's is refused.
4. Once it's linked, you can turn off "Password sign-in" if you like.

## Behind a VPN

Upload your VPN provider's WireGuard file in Settings → VPN. Umbra runs
the tunnel itself (the container needs no extra privileges), and all its
torrent traffic goes through it; if the tunnel drops, every torrent stops
until it's back. Nothing falls back to your normal connection. The top
bar shows whether the VPN is up and the address peers see.

**Several VPNs.** You can save more than one WireGuard file (another
server, another provider), each with its own forwarded port, and choose
which one is in use with "Use this one". With "Switch when down" turned
on, Umbra moves to the next saved VPN once the one in use has been down
for the minutes you set (5 to start with), going round the list until
one connects. It only ever switches to another saved VPN, never to your
normal connection, and it doesn't switch back by itself.

**Port forwarding.** Behind a VPN, peers can only connect in if the VPN
provider forwards a port to you. With a provider where you set one up on
its website (AirVPN: Client Area → Ports; Windscribe and others), enter
it in Settings → VPN → "Forwarded port" (each saved VPN has its own),
and Umbra listens on it inside
the tunnel (if the provider asks for a local port, give the same
number). Umbra never opens a port on your router. Providers that hand
out ports on request (ProtonVPN's NAT-PMP) aren't supported, and
Mullvad and IVPN no longer forward ports.

## Using it with Radarr, Sonarr and other apps

Umbra speaks qBittorrent's Web API (it answers as qBittorrent 5.3.0), so
Radarr, Sonarr, Prowlarr, autobrr, cross-seed and dashboards such as
Homepage work with it unchanged. They sign in with Umbra's **app
password**, not your account's password: find it in Settings → Security
→ "Apps that speak qBittorrent". It opens only this API, and one password
serves every app.

In each app, add a **qBittorrent** download client:

| Field | What to enter |
|---|---|
| Host, port | Umbra's address and web port, e.g. `umbra` and `7979` (no separate port; the API is at `/api/v2`) |
| URL base | Only if you set `UMBRA_URL_BASE` |
| Username | Anything (e.g. the app's name) |
| Password | The app password |

- **autobrr:** Settings → Clients → qBittorrent, host `http://umbra:7979`.
- **cross-seed:** `torrentClients: ["qbittorrent:http://radarr:APP-PASSWORD@umbra:7979"]`.
- **Homepage:** a `qbittorrent` widget with `url: http://umbra:7979` and the app password.
- An address in Settings → Security → "No sign-in needed from" gets in
  without a password, as qBittorrent's bypass list does. Behind a reverse proxy, every request
  comes from the proxy's address: don't add it to the list.
- As with qBittorrent, the app must see the downloads at the same path as
  Umbra does (or set a remote path mapping).

Differences from qBittorrent worth knowing:

- **Wrong passwords lock nobody out.** qBittorrent bans an address after
  five; behind one proxy that shuts out every app. The app password is
  random and too long to guess.
- **Apps can change only a few settings:** speed limits, slow mode
  (qBittorrent's alternative speed limits), queue sizes and the default
  download folder. Sign-in, the VPN, peer discovery and the listen port
  are only changed in Umbra itself. Other preferences are accepted and
  ignored.
- **Categories an app creates** appear in Settings → Downloads. Changing a
  torrent's category never moves its files.
- **Seed goals** (ratio, seeding time, time with nothing uploaded) come
  from the torrent itself (what Radarr or Sonarr sent), else its category,
  else Settings → Seeding. At a goal a torrent is only ever stopped: it
  stays listed until you, or the app that added it, remove it. An app that
  asks for removal at the goal gets it stopped there instead (Radarr and
  Sonarr remove it themselves once imported). A torrent you start again
  after it stopped at a goal seeds on (qBittorrent would stop it again).
- **Downloads wait for disk space.** A download that would take its disk
  below Settings → Downloads' "Keep this much disk space free" (5 GB by
  default) waits until there's room; apps see it as queued (`queuedDL`).
- **Not offered:** sequential download, first and last pieces first, super
  seeding, automatic torrent management, renaming torrents, files or
  folders, and qBittorrent's API key (use the app password with Bearer).
  Apps asking for these get "done" and nothing happens (Umbra notes it
  once in its log). RSS and search answer with nothing. Content layout is
  always "Original".

## Switching from qBittorrent

Umbra doesn't import qBittorrent's state; you move your torrents across
by hand. Nothing downloads again: a torrent added with its folder
pointing at files that are already there shows **Checking** while Umbra
reads them, then seeds.

1. **Stop qBittorrent** and leave it stopped. Two clients must never run
   the same torrents: they'd both write to unfinished files, and a
   private tracker sees your account announce twice.
2. **Copy out its `.torrent` files.** qBittorrent keeps one for every
   torrent, named by its info hash, in its `BT_backup` folder:
   - Linux: `~/.local/share/qBittorrent/BT_backup`
   - Docker (linuxserver.io image): `/config/qBittorrent/BT_backup`
   - Windows: `%LOCALAPPDATA%\qBittorrent\BT_backup`
   - macOS: `~/Library/Application Support/qBittorrent/BT_backup`
3. **Set up your categories** in Settings → Downloads with the same
   folders qBittorrent used (its Save path column shows them). Torrents
   with no category go to the default folder there.
4. **Add the torrents** in Umbra's Add dialog (it takes many `.torrent`
   files at once), choosing the category whose folder holds their files.
   Add a group at a time: one category, then the next. Or copy them into
   the watch folder's subfolder for each category (see "Watch folder").
5. **Point your apps at Umbra** as above.

What doesn't come across:

- **Ratios and seeding times** start again from zero, and so do the
  totals uploaded and downloaded.
- **Tags**, per-torrent speed and seed limits, and trackers you added by
  hand are set again in Umbra.
- **Files renamed in qBittorrent**, or torrents saved with "Don't create
  subfolder", aren't found where the torrent says, so they'd download
  again. Put them back as the torrent names them first, or leave those
  torrents in qBittorrent until they're done.
- **Unfinished downloads** are best left to finish in qBittorrent first
  if it keeps them in a separate folder ("Keep incomplete torrents in"):
  Umbra looks for a torrent's files only in its category's folder, and
  would start those over.

## Watch folder

For a browser or a tool that saves `.torrent` files (a "blackhole"
setup) rather than talking to Umbra's API: set Settings → Downloads →
"Watch folder", and every `.torrent` file put there is added and
started. So is a `.magnet` file holding a magnet link, as Sonarr's and
Radarr's "Torrent Blackhole" write. A file in a subfolder named after a
category (`watch/movies/`) gets that category, and so its folder.

Each file is then renamed to end in `.added`, or `.failed` if it
couldn't be added (not a torrent, or one Umbra already has); the Logs
page says why. Nothing is deleted. The folder is looked at every 5
seconds, which works on network folders (NFS, SMB) too, and a file still
being copied in is left until it's whole. It must be a folder of its
own, not one torrents download into. In Docker, mount it into the
container and give the path as mounted; Umbra needs to write there to
rename files.

## Creating torrents

"Create torrent…" (the arrow beside Add, or the link in the Add dialog)
makes a `.torrent` file to give to a tracker or a friend.

- **What to share.** A file or folder on the server, chosen from the
  download folder and the categories' folders (only those: Umbra won't
  share anything else it can see), or one from this computer: drop or
  choose a file or a folder, and pick the category whose folder it goes
  to. Uploaded files stay there, since Umbra seeds from them; a name
  that's already taken there is refused, never overwritten. Hidden
  files (`.DS_Store` and the like) are left out.
- **Uploads** go in pieces of 8 MB. If the connection drops, Umbra tries
  again by itself; if the page is closed, choose the same files again to
  carry on where it stopped. An upload that would take the disk below the
  level Settings → Downloads keeps free is refused before it starts, and
  one left unfinished for a day is deleted.
- **The details:** trackers (a blank line between tiers), private (on
  once there are trackers: peers then come only from them), a comment,
  a source if your tracker asks for one, and the piece size under "Show
  advanced" (Automatic suits nearly everything).
- **Making it.** Umbra reads every file once, in the background, one
  torrent at a time; the status bar shows how far it's got, and the
  dialog can be closed. Then "Download .torrent". With "Start seeding"
  the torrent is also added to the list, seeding from where its files
  are, without reading them again. A file that changes while it's read
  (a download still being written) stops it with a message, rather than
  making a torrent of something that's no longer there.

## Saving files to your computer

Umbra may be on another machine, or in a container you can't reach into.
Its finished files can be saved from the web page to the computer or
phone you're using, signed in as yourself.

- **One file:** in the Files tab, the button at the end of a finished
  file's row. The browser saves it under its own name, and if the
  connection drops it can carry on where it stopped (the browser's
  Downloads list offers to resume it).
- **A whole torrent:** right-click it (on a phone, ⋯) and "Save to this
  computer", once all of it is there. A torrent of one file is that
  file; a torrent of several comes as a zip, with its folder inside and
  skipped files left out. The zip isn't compressed (video doesn't
  shrink), and the browser knows its size from the start, so it shows
  the time left. A zip can't resume, though: if the connection drops, it
  starts again. For a big one, the Files tab's one-at-a-time is safer.
- **Only for you:** someone signed in, or the API key (`curl -H
  "X-Api-Key: …" -OJ https://umbra.example/api/v1/torrents/<hash>/data`).
  Never through the app password that Radarr and the others use, and
  only a torrent's own files: nothing else on the server. Files are
  always saved, never opened in the browser, and each download is in
  the log (who and what).
- **Off:** Settings → Security → "Save files to a computer" turns it off;
  the buttons go, and the server refuses.

## Email notifications

Settings → Notifications sends email through a mail service you already
have: your email provider's SMTP server (many want an "app password"
there), or a relay on your network. Umbra runs no mail server. Fill in
the server, press "Send" to try it, then turn on "Send emails".

You choose what's emailed: a download finishing (several at once come in
one email), a torrent with a problem (an error, its files gone, or every
torrent stopped), the VPN down for 5 minutes and back again (and a
switch to another saved VPN), and the
disk below the level Settings → Downloads keeps free. Each is told once,
not again until it has cleared, and a restart doesn't repeat what's
already so. Mail goes out over your normal connection, not the VPN. The
password is stored encrypted and is only ever sent over an encrypted
connection.

## Backups

System → Backup → "Download" saves one file from your browser: the
settings, accounts and app password, the categories, and every torrent
with its folder, tags, limits and how much of it is already downloaded.
Your downloaded files aren't in it. Keep it somewhere safe: it holds
your accounts.

Stored passwords (the app password, the VPN config, the mail password)
stay encrypted with Umbra's secret key, which isn't in the backup. If you
don't set `UMBRA_SECRET_KEY`, keep a copy of `secret.key` from the data
folder with your backups.

To put one back, stop Umbra and restore into a new, empty data folder
(Umbra refuses one in use):

```sh
docker run --rm -v umbra-new:/config -v "$PWD:/backup" \
  ghcr.io/saltglass/umbra restore /backup/umbra-backup-2026-11-01-120000.tar.gz
```

Copy `secret.key` into the new data folder if you use one (the restore
says whether the key matches), then start Umbra on it. Torrents carry on
where they were, without checking their files again. If the files may
have changed since the backup, use Recheck on them.

## Upgrading

Pull the new image and recreate the container (`docker compose pull &&
docker compose up -d`). Umbra upgrades its database as it starts, and
first keeps a copy of it from before in the data folder's `backups`
folder (the last 3). Going back to an older version isn't supported; if
you need to, stop Umbra and put that copy back as `umbra.db`. Download a
backup (System → Backup) before a big upgrade.

## Getting help

System → Logs shows Umbra's recent log, filtered by level or torrent;
tracker problems and anything that went wrong are there in plain words.
Passwords, keys and tracker passkeys are hidden from every line, so it
can be shared. When reporting a problem at
https://github.com/saltglass/umbra/issues, give the version
(`umbra version`, or `docker exec umbra /umbra version`) and the lines
from around the time it happened.

## Developing

Needs Go (see `go.mod`), Node 24, [just](https://just.systems) and
golangci-lint. `just` lists every task; the main ones:

- `just dev`: the app at http://localhost:7979 with live reload, kept to
  this computer (`UMBRA_LOOPBACK_ONLY`: nothing beyond 127.0.0.1 is
  reached)
- `just demo`: the same with about 30 made-up torrents (the ones in the
  screenshots) that really
  download and seed, on this computer only (sign in as demo / umbra-demo)
- `just test`, `just lint`: both must pass before committing
  (`git config core.hooksPath .githooks` enforces it)
- `just gen`: regenerate code after changing `api/openapi.yaml`
- `just build`: `bin/umbra` with the web app inside
- `just build-desktop <os> <arch>`: the same for a desktop app's helper
  (`darwin arm64`, `windows amd64`, `linux amd64`)
- `just image-local`: a container image for this computer, as
  `ghcr.io/saltglass/umbra:dev`

How it's built, and why, is in [CLAUDE.md](CLAUDE.md).

## License

GPL-3.0. See [LICENSE](LICENSE).
