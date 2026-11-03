# M5 plan: reliable VPN tests, and a forwarded port

Written 2026-10-31, after Checkpoint 2 of M4. Dan answered the questions
at the end the same day:

1. His provider was **Mullvad**, which stopped forwarding ports in 2023,
   so port forwarding moved to "Later". The same evening he subscribed to
   **AirVPN**, which forwards a port you create on its website, and that
   way comes back into M5 (step 2). Asking the provider for a port
   (NAT-PMP, ProtonVPN's way) stays in "Later": there's nothing real to
   test it against. Its design is below.
2. When the port changes, **restart the engine**.
3. A check with his real VPN: none at first; with AirVPN, yes, at the
   checkpoint (no torrents, so nothing joins a swarm).

The VPN, its kill switch and Settings → VPN have worked since M1 and M2.
Left: **the VPN tests aren't fully reliable** (about 2 runs in 100 of the
tests that download through the test tunnel fail when the machine is
busy, found in M1), and **peers can't connect in** behind the VPN.

**Size: medium.** The tests are a hunt (until the cause is found, the fix's
size isn't known); the forwarded port is small, since the engine can
already listen inside the tunnel (an M1 test shows it).

## Steps

### 1. Reliable VPN tests (small–medium, unknown)

Measure first: the VPN tests 200 times alongside the other engine tests,
on this Mac and in the Linux container `just load` uses. Then find what
fails (the tunnel's handshake, the test seeder, or a download that stalls
inside the tunnel's network stack) and fix the cause, not the timeout.
Done when 200 runs in a row pass. If the cause turns out to be in
wireguard-go or gVisor, I'll stop and tell you before changing either.

*Done 2026-10-31.* What failed, and the fix for each:

- **A crash in Umbra's patched anacrolix** (1 run in 200): change 2 of
  the patch forgets a dropped torrent's tracker entries, and a piece
  checked after the drop (the client closing mid-check, as Umbra does
  when the VPN drops) then panicked, taking the whole process down. Fixed
  with Dan's OK as change 8 of the patch (d1601db).
- **The test VPN server lost its port** to another test process (it
  checked the port on IPv4 only; WireGuard binds IPv4 and IPv6). It now
  holds the port until WireGuard takes it, also across a restart.
- **A download through the tunnel stuck at 0%**: anacrolix's lost request,
  which the other download tests already guarded against (`unstick`); the
  VPN download tests now do too.
- The timeouts M1 saw on a busy machine didn't come back: an earlier
  measurement that did time out was the Mac and Linux runs and a full test
  run all at once, on 8 cores.

Then, after the fixes, 200 runs on the Mac and 200 in Linux (the
container `just load` uses), four at a time, with nothing else running:
none failed.

### 2. A forwarded port from the VPN provider (small)

For providers where you create the port on their website (AirVPN,
Windscribe and others); it stays the same.

- **Settings → VPN, "Port forwarding":** off by default, or "A port set
  at my VPN provider" and its number. Help text: create it in the
  provider's account (AirVPN: Client Area → Ports), with the same number
  as the local port. Built in the style of the page's other sections (not
  drawn in the design).
- **The engine** listens on that port inside the tunnel and nowhere else;
  nothing is sent to the user's router. Trackers learn the port. Changing
  it restarts the engine (Dan, 2026-10-31).
- **Status:** Settings → VPN and the VPN popover show "Port 41234,
  forwarded by your VPN"; the status bar's "Incoming connections: working"
  shows once peers do connect in.
- **The qBittorrent API** reports it as `listen_port`.
- **Tests:** a peer on the far side of the test tunnel reaches the port;
  with forwarding off nothing listens (extending
  `TestVPNUsesThePortTheProviderForwards`); the setting is checked (a port
  from 1024 to 65535); the API and the qBittorrent API report it.

*Done 2026-10-31.* As above: Settings → VPN → "Forwarded port" (empty is
off), the line under it saying whether peers connect in, the VPN
popover, `listen_port` in the qBittorrent API, `PUT /vpn/port-forwarding`.
Checked with Dan's AirVPN account: AirVPN's port test reached Umbra
through the tunnel and Umbra counted an incoming connection. That check
found a crash: a connection closed straight away (the port test, a probe)
has no address in the tunnel's network stack, and anacrolix asks for it
after closing one it doesn't want. Tunnel connections now keep their
addresses (9e97a4b). Also found on the way: `UMBRA_LOOPBACK_ONLY` didn't
stop Settings → VPN's address check reaching Cloudflare; development now
reaches nothing beyond 127.0.0.1 (6fa413c).

### 3. Finish (small)

README (port forwarding with a provider's port), CLAUDE.md, PLAN.md.

**Checkpoint:**

- The VPN tests' 200 clean runs, on the Mac and in Linux.
- **With AirVPN:** a one-off Umbra with your AirVPN config and no
  torrents (DHT and peer exchange off, so nothing joins a swarm). You see
  it connect and show AirVPN's address, set your forwarded port in
  Settings → VPN, and press the port's test button in AirVPN's Client
  Area, which checks from AirVPN's side that the port reaches Umbra.

*Passed 2026-10-31; M5 marked done by Dan 2026-11-01.* 200 clean runs on
each; AirVPN's port test said open, Umbra counted the incoming connection
and didn't crash.

---

# Later: asking the VPN provider for a port (NAT-PMP)

The design, kept for when it's built (written for M5, moved out the same
day). The second way below, a port set on the provider's website, is M5's
step 2.

Behind the VPN, Umbra only connects out. That works, but it finds fewer
peers, and two peers that both only connect out can never reach each
other. Many VPN providers will forward a port through the tunnel; Umbra
would ask for one when turned on, keep it, and listen on it. Off by
default. **Size: medium.**

## How providers forward ports

They do it in one of two ways, and Umbra would handle both:

1. **Asked for through the tunnel (NAT-PMP).** Umbra asks the provider's
   gateway, inside the tunnel, for a port; it gets one for 60 seconds and
   asks again before it runs out. ProtonVPN works this way. The port can
   change after the tunnel reconnects.
2. **Set on the provider's website.** You pick or get a port in your
   account there (AirVPN, Windscribe and others), and type it into Umbra.
   It never changes on its own.

Private Internet Access uses an API of its own, and Mullvad and IVPN no
longer forward ports at all. PIA can come later if someone needs it.

Whichever way, **nothing ever goes to your own router or local
network**: the request travels inside the tunnel to the provider, as
CLAUDE.md requires ("never open a port on anyone's router").

### Port forwarding in the engine (medium)

- A small NAT-PMP client that talks only through the tunnel, to the
  provider's gateway. The gateway is the tunnel's DNS server unless you
  set another one (for ProtonVPN they are the same address, 10.2.0.1). It
  asks for TCP and UDP, so uTP and the DHT get incoming connections too.
- Asked for once the tunnel is connected, renewed every 45 seconds (the
  ports last 60), and given up when the tunnel goes down. Asked for again
  when it comes back.
- The engine listens on the port it's given and tells trackers about it.
  If the port changes, the engine is restarted on the new one (Dan,
  2026-10-31: a few seconds' pause for every torrent; with ProtonVPN this
  happens only after the tunnel has dropped, when everything is stopped
  anyway).
- If the gateway doesn't answer or refuses, torrents still run, connecting
  out only, as now; Settings → VPN says why, and Umbra keeps asking every
  few minutes.
- A fixed port from the provider's website is used as is, with no asking.

**Tests**, against the test WireGuard server with a fake NAT-PMP gateway
inside its network: the port is asked for and listened on, and a peer on
the far side reaches it; it's renewed before it runs out; a new port after
the tunnel reconnects moves the engine to it; a gateway that refuses or
doesn't answer leaves torrents running and says why; nothing is sent
anywhere but the tunnel (the existing guard counts any packet beyond the
VPN server); off by default, nothing is asked. A fixed port is listened on
with no request at all.

### Settings, status, and both APIs (small–medium)

- **Settings → VPN, "Port forwarding":** Off · Ask the VPN for a port
  (NAT-PMP, e.g. ProtonVPN) · A port set at my VPN provider [number].
  The gateway address is under "Show advanced". Built in the style of the
  page's other sections (not drawn in the design).
- **The status:** Settings → VPN and the top bar's VPN popover show "Port
  51820, forwarded by the VPN", when it was last renewed, or why there's
  none.
- **The qBittorrent API** reports the forwarded port as `listen_port`
  (cross-seed and dashboards read it).

### Finish

README (port forwarding, which providers), CLAUDE.md, PLAN.md, and `just
vpn-demo`: the tests' WireGuard server and fake gateway on loopback, with
an Umbra behind them that has the config loaded and no torrents, to see it
work without a real VPN. Then a check with a real provider that forwards
ports.
