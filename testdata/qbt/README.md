# Recorded qBittorrent traffic

What Radarr, Sonarr, Prowlarr, autobrr, cross-seed and Homepage really say
to qBittorrent 5.3.0, and what it answers. This is the contract for
Umbra's qBittorrent-compatible API (`/api/v2`): tests replay these
requests against Umbra and expect the same status codes and every field
recorded here, with the same JSON types (docs/m3-plan.md).

Recorded in the dev stack (`just dev-stack`), on made-up torrents, with
the stack's dev-only account. Nothing secret is in them: passwords, API
keys and session cookies are replaced with `REDACTED` before anything is
written, by name and, as a second net, wherever their values appear
(`tools/stack/record.go`, tested in `record_test.go`).

`reference/by-hand.jsonl` is different: qBittorrent's answers to reads
no caller made in these flows (`sync/maindata`, `transfer/info`,
`torrents/files`, `torrents/tags`, `app/buildInfo`, ...), asked by hand
with curl, so the contract covers them too.

## Format

One folder per caller, one file per flow, one exchange per line (JSON
Lines):

```json
{"seq": 2, "at": "2026-10-30T01:46:53Z",
 "request":  {"method": "POST", "path": "/api/v2/auth/login",
              "headers": {"Host": ["proxy:8104"], "Content-Type": ["application/x-www-form-urlencoded"]},
              "form": {"username": ["dev"], "password": ["REDACTED"]}},
 "response": {"status": 204,
              "headers": {"Set-Cookie": ["QBT_SID_8080=REDACTED; HttpOnly; SameSite=Lax; expires=…; path=/"]}}}
```

- A request has `query`, and a body as `form` (form-encoded), `parts`
  (multipart: a .torrent file's bytes in `base64`), `json`, `body` (text)
  or `body_base64`. An answer has `json`, `body` or `body_base64`.
- Headers the proxy or Go's HTTP stack add (Content-Length,
  Accept-Encoding, X-Forwarded-*) are left out. `Authorization` keeps its
  scheme: `Basic REDACTED`.
- An exchange repeated with nothing changed (a caller polling) is kept
  twice, not every time.
- Answers are uncompressed: the proxy drops the callers' Accept-Encoding.

## Recording

`just dev-stack-record <caller> <flow>` starts recording one caller into
`testdata/qbt/<caller>/<flow>.jsonl`, replacing an earlier recording of
that flow; `just dev-stack-record <caller>` stops. Each caller reaches
qBittorrent through its own port on the stack's proxy, so a recording
holds only its caller's traffic. Restarting the proxy stops every
recording. Recording works only while the apps use qBittorrent (`just
dev-stack-use qbittorrent`, as the stack starts): these are its answers,
and Umbra is held to them.

Re-record when qBittorrent or a caller changes version (the versions are
pinned in `dev/stack/compose.yaml`): run the flows below, in order, from a
freshly set-up stack, and check the diff.

Addresses: Radarr http://127.0.0.1:7992, Sonarr :7993, Prowlarr :7994,
autobrr :7997, Homepage :7996, qBittorrent :7990; every account dev /
umbra-dev-stack.

## The flows

Each flow says what to do in the caller (its web page, or its API with the
key in `tools/stack/main.go`) while it's recorded. qBittorrent's own
address (:7990) isn't recorded, so changing something there directly is
not part of a flow.

### Radarr (Radarr 6.4.4)

| Flow | What to do |
|---|---|
| `test` | Restart qBittorrent (so the session is new), then Settings → Download Clients → qBittorrent → Test. Radarr signs in with HTTP Basic auth on every request; it calls `auth/login` only if that fails. |
| `grab` | Monitor The General and search for it; stop once it's downloading. |
| `import` | Straight after `grab`: let it finish; Radarr follows the progress and imports. |
| `test-apikey` | Create an API key in qBittorrent (`app/rotateAPIKey`), put it in Radarr's client with no username or password, Test. Radarr sends `Authorization: Bearer`. |
| `grab-options-to-import` | Client set to Initial State "Force Start", priority "First", Post-Import Category `radarr-imported`; indexer Seed Ratio 0.01. Grab Nosferatu and let it import: `ratioLimit` on add, `topPrio`, `setForceStart`, `setCategory`. With a post-import category Radarr stops looking at the torrent, so it never removes it. |
| `remove-completed` | Client back to defaults, indexer Seed Ratio 0 (saved despite the warning). Grab His Girl Friday: qBittorrent stops it on finishing, Radarr imports and removes it with `deleteFiles=true`. |

### Sonarr (Sonarr 4.0.20)

| Flow | What to do |
|---|---|
| `test` | As Radarr's. |
| `grab`, `import` | Monitor Bonanza season 1 and search for the season: the indexer has a 3-episode pack. |
| `remove-queued` | Monitor The Lucy Show S01E02 and search; while it downloads, remove it from Activity → Queue with "Remove from download client" on: `torrents/delete` with `deleteFiles=true`. |

### Prowlarr (Prowlarr 2.7.0)

| Flow | What to do |
|---|---|
| `test` | Settings → Download Clients → qBittorrent → Test. |
| `grab` | Search "Plan 9" and grab a result. |

### autobrr (autobrr 1.88.0)

Setup gives it qBittorrent with its download rules on (at most 2 active
downloads, ignoring slow ones), the fake indexer as a Torznab feed, and
two filters that start off. To make a filter push now: turn it on, then
clear the feed's cache and run it (Feeds → … → Clear cache, Force run).

| Flow | What to do |
|---|---|
| `test` | Settings → Clients → qBittorrent → Test. |
| `push` | Turn on the Detour filter and run the feed: autobrr checks the active downloads, adds the torrent (`paused` and `stopped` both sent), then reads its trackers. |
| `reannounce` | Turn on the Reefer Madness filter and run the feed. Both trackers refuse that release ("Unregistered torrent"), so autobrr keeps reading the trackers and reannouncing until it gives up. |

### cross-seed (cross-seed 6.13.7)

| Flow | What to do |
|---|---|
| `startup` | Restart the cross-seed container. |
| `search-inject` | `just dev-stack-cross-seed <hash>` with the hash of a finished torrent that has a copy on the other tracker (Night of the Living Dead after Radarr's first grab): it finds the copy and adds it with `skip_checking=true`, pointing at the same files. |

### Homepage (Homepage 2.7.0)

| Flow | What to do |
|---|---|
| `widget` | Restart Homepage (so it signs in again), then open http://127.0.0.1:7996 for 20 seconds. |
