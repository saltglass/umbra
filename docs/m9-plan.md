# M9 plan: saved VPNs, and switching when one is down

Written 2026-11-05. Dan's idea: save several VPN configs, switch between
them by hand, or have Umbra switch when the one in use has been down for a
set time; each config keeps its own forwarded port. Dan answered the
questions the same day:

1. **Switching when down is off by default**, with a 5-minute wait
   (1 to 120 minutes).
2. **A switch is emailed** (Settings → Notifications' VPN setting).
3. **It keeps trying**: with every saved VPN failing it goes round the
   list for ever, one wait each. It never leaves the VPN either way.

**Size: medium.** The VPN, its kill switch and the engine don't change:
switching is the same as uploading a new config today (the tunnel closes,
a new engine starts behind the next one). The work is storing several
sealed configs, a small watcher that decides when to switch, the API,
Settings → VPN, and one email.

## What the person sees

Settings → VPN keeps its status box (state, IP peers see, last
handshake). Below it, **Saved VPNs**: each with its name (the server's
name to start with; renamable), its server and public key, its forwarded
port, and which one is **In use**. Each row: **Use this one**, **Edit**
(name, forwarded port, a new .conf file), **Remove**, and arrows to move it
up and down: the order is the order switching tries them in. **Add a VPN**
takes a .conf file as before.

**Switch when down** (off by default): "If the VPN in use has been down
for **5** minutes, try the next one in the list." After an automatic
switch, the page says so: "Switched here from *A* at 14:02: it was down
for 5 minutes."

## How it behaves

- **Each config has its own forwarded port.** (Until now the port belonged
  to the VPN account and stayed when the config was replaced.) Switching
  starts the engine on the new config's port.
- **The first VPN added is used straight away** (as uploading one is
  today). Later ones are saved and wait: adding one never interrupts the
  one in use.
- **What counts as down:** the kill switch's own `down` (no handshake for
  180 seconds, or the tunnel failed, or the IP check found the real
  address), `connecting` that never connects, or a tunnel that can't even
  start (its server's name doesn't resolve). The wait is counted from
  then, so "5 minutes" is 5 minutes of the kill switch having stopped
  everything. A VPN that can't be used at all (unreadable after the
  secret key changed) is held, not down: no switching from or to it.
- **It goes round the list in order**, from the one in use to the next,
  wrapping at the end, skipping unreadable ones. Each switch restarts the
  wait for the new one, so with every VPN down it keeps going round, one
  wait each.
- **It never switches back by itself:** finding out whether the first
  choice works again would mean leaving the one that does. "Use this one"
  does it by hand.
- **Never outside the VPN.** Switching only ever picks another saved VPN.
  The engine with the computer's own network is still only the one with no
  VPN saved, after "Start without VPN".
- **Removing the VPN in use** switches to the next saved one. Removing the
  last one holds every torrent, as removing the VPN does today.
- **Upgrading:** the one stored config becomes the first saved VPN, named
  after its server, keeping its forwarded port, and in use.
- At most 20 saved VPNs.

## Emails

Under Settings → Notifications' VPN setting: "Umbra switched VPN: *A* was
down for 5 minutes, so torrents now go through *B*." The "VPN down" and
"VPN back" emails stay as they are.

## API (native, `/api/v1`)

`GET /vpn` gains the saved list, the one in use, the switching setting and
the last automatic switch. `POST /vpn/configs` adds one; `PATCH
/vpn/configs/{id}` renames it, sets its port or replaces its file; `DELETE
/vpn/configs/{id}` removes it; `POST /vpn/configs/{id}/use` switches to
it; `PUT /vpn/order` sets the order; `PUT /vpn/failover` the switching.
`PUT /vpn/config`, `DELETE /vpn/config` and `PUT /vpn/port-forwarding`
go (CHANGELOG). The qBittorrent API still reports the port in use as
`listen_port`.

## Tests

- Settings: several configs stored sealed (no private key in the
  database), each with its port; the old single config upgraded with its
  port; removing the one in use moves to the next, removing the last holds;
  order; switching's limits; an unreadable config stays "a VPN".
- Switching (with the test WireGuard server): not before the wait; after
  it, to the next; round the list with every one failing, never to the
  computer's network; each with its own port; not when off, or with one
  VPN.
- The email, once per switch.
- API: no config text or private key in any answer; 404 for an unknown
  id; validation in words.
- The existing VPN tests keep passing.
