# Umbra web UI: build plan

Spec: the Claude Design canvas "Umbra Web UI"
(private to Dan), read 2026-10-28:
`umbra.css` (tokens and component classes), `Main` (desktop app and every
overlay), `Settings` (Speed, VPN, Logs), `Phone` (list and detail),
`VpnStates`. The mockups are a reference: everything is re-implemented in
React. Copy in the mockups is kept word for word.

**Since M7 (2026-11-03) the look is themable** (docs/m7-plan.md): the
canvas still sets the layout and the copy; how it looks comes from a
*look*. Paper ("Paper and ink", Dan's choice from four mockups) is the
default; Classic is the canvas's own violet look. Each person can pick a
look, an accent colour, three fonts and a corner style in Settings →
Appearance.

## Where things live

```
web/                          React app (Vite), built into internal/ui/dist
  src/styles/tokens.css       each look's palettes (dark the base, .light
                              over it) and its shape (section titles, labels,
                              rules, sidebar, bar ends, down/up colours) and
                              its own fonts and corners. A look is edited here.
  src/styles/globals.css      Tailwind layers; maps tokens onto shadcn's names;
                              the shape utilities (section-title,
                              column-label, rule-t, rule-b)
  src/styles/fonts.ts         every font offered, bundled
  src/lib/look.ts             the looks, fonts and corner scales on offer, and
                              fitting any accent colour so it stays readable
  src/lib/theme.ts            applies mode and look to the page (and the copy
                              index.html applies before the first paint)
  src/components/ui/          shadcn primitives, restyled through tokens
  src/api/                    generated types (openapi-typescript) + query hooks
```

Fonts: ten families bundled with the app (@fontsource, Latin only), never
loaded from Google, so a self-hosted install makes no outside requests.
Interface: Instrument Sans (Paper), Inter (Classic), IBM Plex Sans,
Source Sans 3. Headings: Newsreader (Paper), Source Serif 4, Fraunces, or
the interface font (Classic). Numbers: Spline Sans Mono (Paper), JetBrains
Mono (Classic), IBM Plex Mono, or the interface font. Each slot can also be
the device's own. Every figure (sizes, speeds, times, dates, counts) is in
the Numbers font; page and dialog titles, the sidebar's sections and the
chosen torrent's name in the Headings font.

Icons: lucide-react (shadcn's default; same 1.75 stroke look as the mockups'
icons, and it has Turtle and Magnet). The logo is the Umbra mark
(`icons/umbra-icon.svg`, drawn in `components/Logo.tsx`) in its own colours.

### Tokens

Every look sets the same names; components use only these (a test fails
on a hard-coded colour in a component). Paper's values below; Classic's
are the canvas's (`umbra.css`).

| Token | Paper dark | Paper light | Used for |
|---|---|---|---|
| `--bg` | #14120f | #f3eee3 | page |
| `--panel`, `--panel-2`, `--raised` | #1b1813, #211e18, #272319 | #faf6ec, #ece5d6, #fffdf8 | bars, the sidebar (panel-2), popovers |
| `--border`, `--border-2`, `--rule` | #2a261e, #3d3729, #6a624f | #ddd5c4, #a79c84, #1b2233 | hairlines; inputs; the strong rules |
| `--fg`, `--fg-2`, `--fg-3` | #f0eadc, #bdb6a4, #9d9684 | #1b2233, #3d4558, #5e6578 | text levels |
| `--accent`, `--accent-2`, `--accent-text` | #ff7a59, #f2b566, #ff8f72 | #c8391a, #1f5fa8, #b0300f | the accent; text in it |
| `--grad` | the accent, flat | same | Classic's violet → cyan; Paper has no gradient |
| `--ink` | #1a0f0b | #ffffff | text on the accent |
| `--down`, `--up` | accent text, info | same | download and upload |
| `--ok/--warn/--bad/--info` (+ `-bg`) | | | statuses, badges, banners |
| `--seedbar`, `--track`, `--sel`, `--sel-line`, `--hover`, `--scrim`, `--shadow` | | | |

A person's accent replaces `--accent`, `--accent-text`, `--ink`, `--grad`,
`--sel`, `--sel-line` and `--focus-ring`, fitted per mode so the colour
stays visible (3:1) and its text and ink readable (4.5:1); `look.test.ts`
checks every palette's contrast the same way.

shadcn's names map onto these (`--background`→`--bg`, `--card`→`--panel`,
`--popover`→`--raised`, `--primary`→the accent button, `--destructive`→
`--bad-solid`, `--ring`→`--accent`, and so on).

## Component tree

```
<App>                                  theme class, QueryClient, router
  /login                               <SignIn>
  / (torrents)                         <AppShell>
    <TopBar>                           logo · <SearchBox> · <SpeedButton>(Popover)
                                       · <SlowModeSwitch> · <VpnIndicator>(Popover)
                                       · settings link · <AccountMenu>(DropdownMenu)
    <Banners>                          VPN down / held · disk almost full
    <Sidebar>                          <FilterGroup> × Status, Categories, Tags,
                                       Trackers · collapse
    <MainPane>
      <Toolbar> | <BulkBar>            selection decides which
      <TorrentTable>                   TanStack Virtual; columns, sort, widths our own
        <ProgressCell> <StatusCell> <TagsCell> <ErrorLine>
        <RowContextMenu>               ContextMenu (+ submenus: Category, Tags,
                                       Queue, Copy)
        <EmptyState> | <NoMatch>
      <DetailPanel>                    drag handle · collapse · Tabs
        <GeneralTab> <TrackersTab> <PeersTab> <FilesTab> | <BulkSummary>
    <StatusBar>                        free space · port · DHT · session totals
    <AddDialog>                        Dialog: <DropZone> · magnet textarea ·
                                       <PendingMagnet> · <DuplicateNotice> ·
                                       <FileTree> · category · <TagInput>
    <RemoveDialog>                     Dialog + RadioGroup
    <ColumnsMenu>                      Popover, drag to reorder (dnd-kit)
    <DropOverlay>                      whole-window drag target
    <Toaster>                          Sonner
  /settings/$page                      <SettingsShell> (nav + page)
    downloads · speed · queue · seeding · connection · vpn · security
  /system/logs                         <LogsPage>
  phone (<768px)                       same routes, phone components:
    <PhoneTopBar> <FilterChips> <TorrentCards> <AddFab>
    <PhoneDetail> (full screen, same four tabs)
```

### shadcn primitives → pieces

| Primitive | Where |
|---|---|
| Dialog | Add, Remove |
| Popover | speed limits, VPN details, Columns menu, tag input |
| DropdownMenu | account menu, bulk "More", phone menu |
| ContextMenu | right-click on rows |
| Tabs | detail panel, phone detail |
| Sonner (toast) | action results, "Download finished", Undo |
| Sheet | phone menu |
| Badge | tab counts, peer flags, "Always on" |
| Progress | thin bar, and the line under each torrent's name (M7); variants: downloading (the accent), seeding, paused, checking, error; ends square in Paper, round in Classic |
| Switch | slow mode, schedule, auto-scroll |
| Select | category, file priority, log torrent filter |
| Checkbox | rows, file tree (with indeterminate), columns menu |
| RadioGroup | Remove dialog choices |
| Command | tag input and category picker search |
| Table | styles only; rows are a virtualized CSS-grid list (36 px rows, 48 px with an error line) |
| ResizablePanelGroup | table / detail panel split |

## Behaviour

- **Keyboard** (ignored while typing in a field): `/` search, `a` Add,
  Space pause/resume, Delete remove, ↑/↓ move, Ctrl/Cmd+A ticks every
  torrent shown, Enter opens/focuses the detail panel, Esc clears the
  ticks or closes. (Only checkboxes and Ctrl/Cmd+A tick; Dan, 2026-10-29.)
- **Live data:** one SSE stream; the server sends a full snapshot, then
  only changed fields. Rows stay in place while the pointer is over the
  list or something is selected; the sort is re-applied when it leaves
  (or at once if the user clicks a column header).
- **Undo** on toasts only for reversible actions (pause, resume, category,
  tags). Never for remove.
- **Browser notification** on "Download finished", asked for once,
  politely, the first time a download finishes.
- **Paste a magnet anywhere** (outside text fields) opens Add with it
  filled in; dragging a file over the window shows the drop overlay.
- **Columns:** sort, resize, show/hide, reorder; saved per user on the
  server.
- **URL holds the view:** filter, search, sort and selected torrent are in
  the URL, so reload and back/forward work.

## Backend calls per screen (native API `/api/v1`, defined in openapi.yaml)

| Screen | Calls |
|---|---|
| Shell | `GET /events` (SSE: torrent snapshot + deltas, global stats, VPN state, banners, finished-download events) · `GET /me` · `GET/PUT /me/preferences` (columns, panel height, sidebar, theme) |
| Top bar | `PUT /transfer/limits` · `PUT /transfer/slow-mode` · `GET /vpn/status` · `POST /vpn/check` |
| Table/actions | `POST /torrents/actions` `{action: pause\|resume\|force-start\|recheck\|reannounce\|queue-top…, hashes}` · `PUT /torrents/category` · `PUT /torrents/tags` · `POST /torrents/move` · `POST /torrents/remove` `{hashes, deleteFiles}` · `GET /torrents/{hash}/magnet` · `GET /torrents/{hash}/file` (export) |
| Sidebar | counts arrive on the SSE stream · `GET /categories` · `GET /tags` |
| General tab | from the stream, plus `GET /torrents/{hash}` for the slow-changing facts |
| Trackers tab | `GET /torrents/{hash}/trackers` (refetched while open) · `POST/PUT/DELETE /torrents/{hash}/trackers` |
| Peers tab | `GET /torrents/{hash}/peers` (polled every 2 s while open) |
| Files tab | `GET /torrents/{hash}/files` · `PUT /torrents/{hash}/files` (wanted, priority) |
| Add | `POST /torrents/inspect` (a .torrent or magnet → name, files, duplicate check; magnets return "fetching" and update over SSE) · `POST /torrents` (add) · `POST /torrents/{hash}/trackers/merge` |
| Settings | `GET/PUT /settings/{section}` per page · `POST /vpn/config` (upload) · `DELETE /vpn/config` · `POST /vpn/start-without` · `GET/POST/DELETE /categories` · Security: `/auth/*`, `/apikey` |
| Logs | `GET /logs?level=&torrent=&q=&before=` · `GET /logs/stream` (SSE) · `GET /logs/download` |

The qBittorrent-compatible `/api/v2` is separate (M3) and the UI never uses it.

## Build order

1. Tokens, fonts, primitives restyled; a static page showing every
   component in dark and light (kept as a dev-only route for checking).
2. App shell: top bar, sidebar, virtualized table, detail panel with its
   four tabs, status bar.
3. Dialogs and overlays: Add, Remove, speed popover, VPN popover, Columns,
   context menu, drop overlay, toasts, banners, empty and no-match.
4. Settings (all seven pages; Speed and VPN as drawn, the rest in the same
   style) and Logs.
5. Phone layouts.

Each step is checked at device scale 1, in dark and light, at 1440 and
400 px wide.

## Decided with Dan (2026-10-28)

- **Order:** M0 first (repo, tooling, a first `openapi.yaml`). Then the UI
  is built against a dev-only mock server that follows that API, while M1
  engine work goes on. The mock never ships in the binary.
- **Port status** is inferred from incoming peers, never from an outside
  checker. The status bar reads "Incoming connections: working" once peers
  have connected in recently, else "No incoming connections yet". (This
  replaces the mockup's "Port 51413 open via VPN".)
- **"Free up space"** on the disk banner filters the list to finished
  torrents, biggest first. Nothing is removed automatically.
- **Theme:** new installs start dark; Dark / Light / Match system in the
  account menu.

## Not drawn in the design (decided here unless Dan says otherwise)

- Settings pages Downloads, Queue, Seeding, Connection and Security: built
  in the style of Speed and VPN, with the contents listed in PLAN.md.
- Sign-in page: logo, username/password, "Sign in with SSO" when OIDC is
  on.
- Account menu: theme (Dark / Light / Match system), sign out.
- Phone menu (☰): Settings, Logs, slow mode, theme, sign out.
- Categories are managed in Settings → Downloads; tags are created by
  typing a new one in the tag input.
