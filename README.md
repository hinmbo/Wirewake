# Wirewake

*Passive Live Network Map.* See who is talking to whom, in 3D or as a flat control
room. It reads packets from a capture file, a synthetic generator or a Linux interface,
and never sends probes.

![Wirewake in the observatory theme, showing generated demo traffic](docs/observatory.png)

<sub>Both themes, here with the generated demo traffic (`wirewake -synthetic`); the flat
[control room](docs/control-room.png) shows the same network as tables and a plan view.
Replace the pictures in `docs/` with your own at any time.</sub>

Contents: [Quick start](#quick-start) · [Run in the background](#run-in-the-background-systemd) ·
[New device alerts](#new-device-alerts) · [One list per network](#one-list-per-network) ·
[Checking and updating](#checking-and-updating) · [Without Go](#without-go) · [Past week](#past-week) ·
[Stats, notes and export](#stats-notes-and-export) · [Flags](#flags) · [Using the UI](#using-the-ui) ·
[Looking back](#looking-back) · [From your router](#watching-from-your-router-experimental) · [From a phone](#from-a-phone-or-another-computer) · [Security and privacy](#security-and-privacy) · [Tests](#tests) ·
[Changes](CHANGELOG.md)

## Quick start

Building from source needs Go 1.22 or newer. The web UI is already built into `ui/dist`, so
Node is only needed if you change the frontend. **No Go?** Each
[release](https://github.com/hinmbo/Wirewake/releases) also carries ready-built programs
(`wirewake-vX-linux-amd64` and `-arm64`); see [Without Go](#without-go).

```sh
go build -o wirewake ./cmd/wirewake

./wirewake -pcap capture.pcap -summary     # text report, then exit
./wirewake -pcap capture.pcap -speed 2     # 3D replay
./wirewake -synthetic                      # generated traffic
```

Then open <http://127.0.0.1:8080>.

### Live capture (Linux)

```sh
sudo setcap cap_net_raw+ep ./wirewake      # once per build
./wirewake -iface eth0                     # find names in /sys/class/net
```

This is preferable to running the whole program with `sudo`. Add `-promisc` to
accept frames addressed to other machines. On a switched network or Wi-Fi you
will still mostly see your own traffic plus broadcast and multicast; seeing
everything needs a mirror port or capturing on the router.

### Without Go

Download from the release page the source zip, the program for your computer
(`uname -m`: `x86_64` is amd64, `aarch64` is arm64) and `SHA256SUMS`, then:

```sh
sha256sum -c --ignore-missing SHA256SUMS   # each file you downloaded should say OK
unzip wirewake-v0.2.zip && cd wirewake
scripts/install-service.sh -n -b ../wirewake-v0.2-linux-amd64
```

`-b` installs that program instead of building one. After that, `wirewake update` also needs
no Go. The checksum check above only catches a damaged download; `wirewake update` goes
further and checks the project's signature (see [Updates from GitHub](#updates-from-github)).

## Run in the background (systemd)

```sh
scripts/install-service.sh -a ~/Downloads/ip2asn-combined.tsv.gz   # -a is optional
```

Run it as yourself, not with `sudo`. It builds Wirewake into `~/.local/bin`
(runnable only by you), asks for `sudo` once to allow capture, and starts a user
service now and at every login. New devices then raise a desktop notification
with no browser open (`-notify`, which needs `notify-send`), and are listed in
`journalctl --user -u wirewake`. Run the script again to update, or with `-i` to
watch another interface. `scripts/uninstall-service.sh` removes it.

- Stop the service before running Wirewake by hand: both want port 8080.
- It watches one interface, and follows it from network to network without a
  restart. Each network keeps its own device list (see below), including public
  ones: `systemctl --user stop wirewake` if you would rather not record them.

## New device alerts

A device on your local network whose MAC address has not been seen before gets a
banner, an entry in the control room feed and the overview, and, if you tick
**Desktop alerts for new and returning devices**, a browser notification (the page must stay
open). External servers never alert.

**Pause notifications** (Alerts section, shown when notifications are on) holds them for
an hour or until 8:00 the next morning. The program keeps the pause, so it covers the
page's and the service's notifications alike and survives a restart (live capture keeps
it in `~/.config/wirewake/paused`). Alerts still show in the page and the journal; nothing
is sent afterwards for what happened meanwhile.

**Quiet hours** (just below it) hold notifications every day between two times, such as
23:00 to 08:00, which may cross midnight. They use your computer's clock, are kept by the
program (`~/.config/wirewake/quiet-hours`) so they apply with the page closed and survive a
restart, and work alongside a manual pause: either one is enough to hold notifications.
Nothing is saved up for afterwards.

For the first minute (`-learn`) devices are recorded silently, with a countdown
at the top. **Known devices** in the overview lists each one with when it was first
seen; **Forget** makes it alert again the next time it sends something, which is
also an easy way to test alerts. **Rename** gives a device your own name (up to 40
characters), shown on the map, in tables, alerts and desktop notifications, and
found by search. Forgetting a device removes its name too, unless another network
also lists it. A chatty device alerts again within seconds of being forgotten.

**Watching a device.** Press **Watch** on it, in **Known devices** or in its
details, to be told whenever it shows up after 30 minutes or more of silence
(`-watch-quiet`). The choice belongs to the network you are on. Nothing is reported
for a device heard within five minutes of Wirewake starting, waking from sleep or
reconnecting, since it was probably there all along. There is no "it left" notice:
a sleeping phone looks the same as one that has gone.

**Clicking a notification** from the service opens the map on that device, in a
new browser tab. It needs `xdg-open` and a notification daemon that reports clicks.

### Extra alerts

Three more alerts, all off until you tick them in the Alerts section. They show as banners
and, like the others, as desktop notifications (and respect pause, quiet hours and silenced
tags). The program keeps the choice (`~/.config/wirewake/rules.txt`).

- **A new device sends a lot at once**: more than 250 kB to the internet within its first
  10 minutes. Once a day per device.
- **A watched device is far busier than usual**: after the first 10 minutes of an hour, its
  traffic that hour, at the same pace, would be five times its usual hour and at least 20 MB.
  It needs half a day of history first. Only for devices marked Watch.
- **A usually quiet device is active overnight**: more than 5 MB between midnight and 6:00
  for a device that moved under 2 MB on most of the past week's nights. It counts only nights
  Wirewake was listening for most of the time, and needs three such nights.

The limits are fixed on purpose. On Wi-Fi without a mirror port, Wirewake sees only its own
computer's traffic and broadcasts, so these will rarely fire for other devices; they work best
on a router or a switch's mirror port.

Treat alerts as hints, not security monitoring. Phones using private addresses
and virtual machines are labelled "private or virtual MAC" and can reappear as
new. A device that copies a known MAC will not alert, one that stays silent
cannot be seen, and nothing is noticed while the program is not running.

## One list per network

On a live capture, a network is recognised by its router's hardware address, read
from the kernel's routing and neighbour tables (nothing is sent). Each network has
its own device list and learns quietly the first time; the names you give devices
follow them from one to another. Click the name beside the badge for the list of
saved networks: call one "Home" or "Office", turn recording off for it (the map
still works, but no devices are saved or reported; turning it back on starts a
fresh map), or delete it with its devices. The network you are on keeps its entry,
and its devices can be deleted once recording is off. Moving to another network starts a fresh map and timeline; a
dropped connection that comes back to the same one keeps both.

Everything is in `~/.config/wirewake` (under `sudo`, root's), readable only by you:

| File | Holds |
|---|---|
| `networks.txt` | each router's MAC, your name for the network, when it was last connected to, and whether to record |
| `names.txt` | your names for devices |
| `net-<router MAC>.txt` | that network's devices: MAC, first and last heard, network name, your name |

The list kept by earlier versions (`known-<interface>.txt`) is taken over by the
first network recognised, and renamed to `.old`. **Start the new version while
connected to the network that list is from.** Delete a `net-` file to relearn that
network, or the folder to start over.

- Until a router is identified, no devices are recorded and the header says so.
  This needs an IPv4 default route on the watched interface.
- A router that is replaced, or a phone hotspot that changes its address each
  time, looks like a new network.
- Many phones use a different private MAC on each network, so a name given on one
  will not follow them.
- A "New network" notification when you have not moved is worth checking: a forged
  router address looks the same.

`-known <file>` keeps a single list instead, and `-known off` keeps nothing.
Replays keep no list unless you give `-known` a path.

## Watching from your router (experimental)

**Experimental:** this has been tested only with a generated capture, not against a real
router. It is opt-in and changes nothing unless you use `-feed`.

On Wi-Fi, a laptop only sees its own traffic and broadcasts, so the map shows little about
your other devices. A router sees everything. If yours runs Linux with `tcpdump` (OpenWrt,
a Raspberry Pi acting as a router, most DIY firewalls), have it send the capture here and
Wirewake treats it as live traffic:

```sh
ssh root@192.168.1.1 'tcpdump -i br-lan -U -s 1024 -w - not port 22' \
  | wirewake -feed - -local 192.168.1.0/24
```

- `-feed -` reads a pcap or pcapng stream from standard input; a file or named pipe works
  too. It is read as it arrives, so nothing is waited for.
- Use the router's LAN interface (`br-lan` on OpenWrt, often `br0` elsewhere). `not port 22`
  keeps the ssh connection that carries the stream out of the capture. `-s 1024` keeps
  enough of each packet to read DNS answers and TLS names; a smaller number saves bandwidth.
- `-local` names your networks. Without it Wirewake guesses from the addresses.
- It needs no special permission here (no `setcap`, no sudo): it reads a pipe, not the
  network. The router needs permission to capture, usually root.
- Packets are stamped with the time they arrive here, so a router with a wrong clock does
  no harm. The devices, notes, tags, alerts and usage charts all work as on a live
  interface. The device list is kept in `known-feed.txt` in the config folder.
- If the connection drops, Wirewake stops with "the feed ended" rather than showing a stale
  map. To keep it running, use a user service that restarts it. Save this as
  `~/.config/systemd/user/wirewake-feed.service`, with your own address and a key that
  logs in without a password (`ssh-copy-id`), then `systemctl --user enable --now
  wirewake-feed`:

  ```ini
  [Unit]
  Description=Wirewake, from the router
  After=network-online.target

  [Service]
  ExecStart=/bin/sh -c "ssh -o BatchMode=yes -o ServerAliveInterval=15 root@192.168.1.1 \
    'tcpdump -i br-lan -U -s 1024 -w - not port 22' | %h/.local/bin/wirewake -feed - -local 192.168.1.0/24"
  Restart=always
  RestartSec=10

  [Install]
  WantedBy=default.target
  ```

  (Install the program first with `scripts/install-service.sh`, or copy the binary to
  `~/.local/bin`; the install script's own service captures the local interface, so
  disable it if you use this one.)
- Weak routers can struggle with a busy `tcpdump`. If the router's CPU climbs, lower `-s`,
  or capture on a better-placed machine: a PC or Pi plugged into a switch's **mirror port**
  can run Wirewake directly with `-iface`.

## Checking and updating

`wirewake doctor` (add `-iface wlp3s0` to pick one) checks the interface, the permission
to capture, the router, `notify-send`, the saved-devices folder and the service, and says
what to do about anything missing. It changes nothing and sends nothing. It also compares
the version the service is running with the one installed on disk, which is the check for
an update that was never restarted. To update, run `scripts/install-service.sh` again from
the newer folder; it says "Updated from v… to v…" and keeps your saved devices. By default
Wirewake never contacts the internet.

A running service also notices, by looking at its own file now and then, that a newer
version has been installed over it. The `?` window then says so (and the button gets a dot)
with the command to restart it. The service answers `/version` on its own address so that
`doctor` can ask it directly.

### Updates from GitHub

Releases are published at <https://github.com/hinmbo/Wirewake/releases>. Two things use them,
and only if you choose to:

- `wirewake update` asks GitHub for the newest release (`-check` only reports). If it is
  newer, it asks, downloads the release, verifies it, and runs the install script from it
  with the same settings your service already has (interface, names, remote port). It
  installs the ready-built program for your computer (x86-64 or ARM64 Linux), so Go is not
  needed; for another system it builds from source, which needs Go. Sudo is asked for once.
  `-y` skips the question.
- `-check-updates` (install script: `-u`) makes the service ask GitHub once a day. When a
  newer release exists, the `?` window says so and shows the command above. It is **off by
  default** and the only thing in Wirewake that goes online; it sends nothing but an ordinary
  request for the newest release, and installs nothing by itself.

Nothing is installed unless the release's checksum list is signed with the project's key,
which is built into the program, and the download matches that list. A release that is
unsigned, signed by someone else, altered or incomplete is refused and nothing changes. The
maintainer's steps are in [docs/RELEASING.md](docs/RELEASING.md).

## Past week

Select a device and the details panel shows its past week: a row for each day, a column
for each ten minutes. Bright where the device was heard, dim where Wirewake was listening
and heard nothing, and empty where Wirewake was not running (which says nothing either
way, so a gap while your computer slept is not shown as the device being away). Hover for
the time. It answers "was it here while I was out?" and starts filling in from the first
run of this version; earlier weeks are not known.

The history lives in the device list for that network (`~/.config/wirewake/net-*.txt`,
the seventh column, plus a `# listened` line), as slot numbers of ten minutes, and is
dropped after a week or when you forget the device. It is only in your own config folder.

### Traffic by the hour

Under the past-week grid, the same panel charts the device's traffic (to and from it, in
bytes) by the hour for the week; hover for an hour's amount. It is stored beside the history
(the eighth column of the same file), a few kilobytes a device, and goes with the device
when you forget it. It counts what Wirewake saw, so it is only as complete as your view of
the network (see above).

## Stats, notes and export

- **Stats pill.** The numbers in the top bar are a button. It opens a small panel with the
  current rate, hosts, conversations, devices known and here, the busiest host (click to
  select it), totals, the source, how much history the timeline holds and any packets not
  counted. Esc or a click elsewhere closes it.
- **Device notes.** *Add note* on a device (in its panel or the device list) keeps up to 200
  characters of your own words with it, by MAC, in `~/.config/wirewake/notes.txt`, across
  networks. Unlike names, notes stay when a device is forgotten.
- **Tags.** *Add tags* on a device (in its panel or the device list) takes up to eight short
  tags, such as `kids`, `work` or `guests`, separated by commas. They are kept by MAC in
  `~/.config/wirewake/tags.txt`. A *Tags* section in the left panel lists the tags in use;
  click one to show only those devices on the map, in the tables and in the device list, and
  click it again to clear. Typing `tag:kids` in the search box does the same. In the Alerts
  section you can tick tags whose devices send **no desktop notifications** (the page still
  shows their alerts); the choice is kept by the program in `silent-tags.txt`, so it holds
  with the page closed.
- **Export CSV.** In the device list: MAC, your name, note, tags, the name it was seen as, vendor,
  here now, watched, first seen, last heard and the days heard of the last seven. Text that
  starts like a spreadsheet formula is made plain, because device names come from the
  network. The file is made in your browser.
- **Import CSV.** The same file, edited in a spreadsheet, can be read back from the device
  list. Wirewake first shows what it would change (how many names, notes and tag lists, and
  how many are emptied) and only applies it when you say so. It reads the *MAC*, *Your name*,
  *Note* and *Tags* columns, skips a column that is not there, ignores devices it does not
  know and never creates one, and refuses files that are too large (1 MB or 5,000 rows).
  Tags are split on commas or semicolons. A cell that is empty clears that value.
- **Save map as image.** In the View section: a PNG of the map as shown, with the labels and
  a line with the version and time.

## From a phone or another computer

Off by default. Start with `-remote 8443` (or install the service with
`scripts/install-service.sh -n -r 8443`) and Wirewake also listens, on that port, over HTTPS.
The page on the computer itself is unchanged and stays on `127.0.0.1`.

1. Open **Remote access** in the side panel (on the computer itself). It shows the address
   and the certificate's fingerprint.
2. **Make a pairing link**. A QR code and a link appear; the link works once and for five
   minutes. Scan it with the phone, or type it in.
3. The phone warns that the certificate is not trusted, because Wirewake made it itself.
   Compare the fingerprint the browser offers (usually under the warning's details) with the
   one on the computer's screen, then continue.
4. Give the device a name and press **Pair**. It gets a cookie that lasts 90 days from its
   last use, and sees the same map, with the same controls.

Unpair a device in the same panel; it is cut off at once, streams included. A paired device
cannot pair or unpair others. While remote access is on, a small "Remote access is on" tag
shows on every page.

What it does and does not protect. Nothing is served to a device without the cookie, except
the pairing page, and wrong tries on it are limited (five from one address in ten minutes,
thirty from anywhere). The cookie is random, kept only as a hash on the computer, marked
secure, HTTP-only and same-site. Traffic is encrypted, but the certificate is only as
trustworthy as the fingerprint check in step 3, so do the pairing on a network you trust.
Pairing is for devices you own: a paired device can see all your traffic metadata and change
names, notes, tags and the mute. The certificate and the list live in
`~/.config/wirewake/remote/`. Without `-remote`, none of this exists.

Two practical limits. The certificate covers the addresses the computer had at start-up; if
they change (a new DHCP address) it is made again, and phones must accept it again.
The cookie belongs to the address it was paired on, so a phone that is later given a different
address for the computer must pair again; a fixed address for the computer in your router
avoids both. And it is plain HTTPS to the computer: reaching it from outside your home network
(port forwarding or a VPN) is up to you, and not advised without a VPN.

## Who owns external addresses

Download the combined file from [IPtoASN](https://iptoasn.com)
(`ip2asn-combined.tsv.gz`, public domain) and point the program at it:

```sh
./wirewake -iface eth0 -asn ip2asn-combined.tsv.gz
```

External hosts then show the network that announces their address. The left panel
lists the busiest owners (click one to filter), and search accepts names or
`AS15169`. Lookups are local. The owner is whoever announces the range, often a
cloud or CDN rather than the service you are using, and the country is where that
network is registered, not where the server is. Replace the file now and then.

## Flags

`wirewake -help` lists them grouped by purpose. Besides flags there is one command,
`wirewake doctor`, described above.

| Flag | Default | Meaning |
|---|---|---|
| `-pcap`, `-iface`, `-synthetic` | | Pick exactly one source |
| `-summary` | off | With `-pcap`: print a report and exit |
| `-listen` | `127.0.0.1:8080` | HTTP address |
| `-check-updates` | off | once a day, ask GitHub whether a newer release exists (see [Updates from GitHub](#updates-from-github)) |
| `-remote` | off | also serve over HTTPS to paired devices at this port or address, such as `8443` |
| `-speed` | 1 | Replay speed, 0.1 to 100 |
| `-loop` | true | Restart the replay when it ends |
| `-promisc` | off | Promiscuous mode |
| `-asn` | | IPtoASN `.tsv` or `.tsv.gz`, to name owners of external addresses |
| `-known` | per network | Keep a single device list in this file, or `off` |
| `-learn` | 1m | Learn devices this long before alerting |
| `-history` | 15m | How far back the timeline reaches; 0 keeps none |
| `-version` | | Print the version (0.1) and exit; also shown in the `?` window |
| `-notify` | off | Send desktop notifications from the program itself (your note on a device is added to its notice) |
| `-away` | 168h | Report a known device that returns after this long; 0 never |
| `-watch-quiet` | 30m | Report a watched device heard again after this long; 0 never |
| `-names` | off | Name external hosts from DNS answers and TLS SNI |
| `-oui` | auto | Wireshark `manuf` or IEEE `oui.txt`, for vendor names |
| `-prefix` | 24 | Assumed IPv4 subnet size (replay only; live reads the real one) |
| `-tick` | 300ms | Update interval, 250 to 500 ms |
| `-flow-ttl` / `-host-ttl` | 1m / 10m | Forget idle entries |
| `-pps`, `-hosts` | 200 / 12 | Synthetic traffic rate and LAN size |

## Using the UI

Switch between two themes at the top right; the choice is remembered, and
selection and filters carry across. Hide idle links, Dim unrelated hosts, Show labels,
Glow and trails, the traffic filters and the timeline's playback speed are remembered
too (in this browser, per address: use the same one each time, such as
`http://127.0.0.1:8080`). **Restore defaults** in the View section puts them back; the
search box and your selection are not remembered.

- **Observatory:** the 3D view described below.
- **Control room:** a flat top-down map (drag to pan, scroll to zoom) with
  sortable host and conversation tables, a traffic graph and a feed of new hosts,
  new conversations and spikes. Roles differ by shape. Moving dashes show
  conversations active in the last 3 seconds, in the direction of the latest
  traffic. Tables list the top 60 rows in the chosen order. The feed starts from
  when the page was opened.

In the observatory, drag to orbit, right-drag to pan, scroll to zoom. Click a node or link to inspect
it; Escape clears. The left panel searches, filters by traffic type and hides
idle links.

The legend shows the figure for each role, and how many hosts have it. Click a row
to highlight those hosts (in the control room the tables narrow too); click it
again or press Escape to clear. The same figures mark hosts in the lists and the
inspector. The **Filters** and **Details** buttons (or `[` and `]`) hide the side
panels, and each section of the left panel folds. Common providers are shown by their usual names ("Cloudflare" for
`CLOUDFLARENET`); the inspector has the registry's full description. Only traffic
types that have been seen are listed.

Selecting something also flies the camera to it. Untick **Glow and trails** if
the frame rate drops; the choice is remembered in that browser. Sparklines cover
only what the page has seen since it was opened. Ripples mark sudden rate jumps.

- **Centre:** your subnets, with the gateway as hub.
- **Outer ring:** external peers.
- **Front disc:** multicast and broadcast.
- **Height:** role (gateway and DNS servers sit higher) plus current byte rate.
- **Comets:** traffic since the last update. More and bigger means more bytes;
  busy views draw fewer per link.

**Half a screen.** At 1100 px wide and below, the side panels stay closed until
you ask for them with **Filters** or **Details** (or select something), one at a
time, and the map centres itself in the space left. Escape closes them. The badge
beside the name says what you are looking at: Live, Replay, or Viewing the past
(click it to return).

**Device presence.** **Known devices** marks those heard in the last 10 minutes as
**Here now** and shows when the others were last seen. One that returns after 7 days
or more (`-away`) raises an **is back** notice, blue on the timeline. Only the
last-seen time is saved, not a history. It reflects what Wirewake heard: a sleeping
or quiet device can look absent, and time Wirewake was switched off before the
current run does not count towards an absence.

**Shortcuts.** Press `?` (or the button in the header) for the list.

## Looking back

The timeline under the map holds the last 15 minutes (`-history`). Drag it, or
press pause to hold the current moment; **Live** returns (it reads **Latest** on a
replay). Point along the bar to see which moment is where. Amber flags mark new
devices: click one to jump there. Capture and alerts carry on while you look back.

- Past views are read-only: Forget and Rename are disabled. Your current device
  names are applied to them.
- One snapshot is kept per second, so shorter spikes can be missed.
- History lives in memory, gzipped and capped at 64 MB, so a very busy network
  keeps less than the full window. It is gone when the program stops, and a replay
  restart clears it.
- Sparklines are hidden in past views, and the control room graph stays live. The
  change feed only reaches back to when the page was opened.
- On replays the header's **Pause replay** still pauses the replay itself. `-history 0`
  turns the timeline off, which also removes the way to hold a live view.

**Playing it back.** Drag to any moment and press play to watch from there at
1×, 2×, 5× or 10×. It moves in one-second steps, the rate history is kept at, and
returns to Live when it catches up. The skip buttons jump to the previous or
next device flag, and only show when the timeline holds one. Space plays or pauses; the arrow keys step one second (ten with
Shift). In a replay, **Pause replay** at the top stops the capture file itself,
while the timeline only changes what you are looking at.

## How it fits together

```
capture -> dissect -> channel -> engine (one goroutine) -> stream -> browser
```

| Package | Job |
|---|---|
| `internal/capture` | pcap/pcapng reader, replay clock, synthetic frames, AF_PACKET |
| `internal/dissect` | Frame to a small `Record` that never aliases the capture buffer |
| `internal/engine` | Sole owner of topology state; rates, roles, decay, bursts |
| `internal/model` | Types sent to the browser |
| `internal/asn` | Local address-to-owner lookup |
| `internal/history` | Bounded in-memory snapshots for the timeline |
| `internal/stream` | Static files and WebSocket |
| `ui/src` | Three.js scene, layout, inspector |

Choices worth knowing:

- **No third-party Go modules.** Packet parsing and the WebSocket server are written
  against the standard library. No CGO or libpcap either.
- **Capture time drives rates.** Pausing or speeding up a replay cannot distort them.
- **Remote hosts are keyed by IP only.** Their frames carry the router's MAC.
- **Live capture drops rather than blocks** when overloaded, and counts it.
- **Layout lives only in the browser**, so the model has no coordinates.

## Roles are guesses

| Role | Evidence |
|---|---|
| gateway | Its MAC carries traffic for off-subnet addresses |
| dns | It answered a DNS query (a gateway that also does this shows as gateway) |
| mdns_chatter | It speaks mDNS |
| wan_peer | Address is not private, link-local or attached |
| lan_host | Any other host with an IP |

For IPv6, a hop limit of 64, 128 or 255 (or neighbour discovery) shows that a
public address is on your own segment.

Device names on your network come from mDNS and DNS answers, DHCP, LLDP and CDP.

**Site names** are off unless you pass `-names` (`install-service.sh -n`). External
hosts then take the name they were looked up by (unencrypted DNS) or addressed by
(TLS SNI), search finds them by it, and the inspector lists up to eight names seen
for a shared address. They are a record of sites visited: held in memory only,
including in the timeline, and gone when Wirewake stops. Treat them as hints. One
address can serve many sites, and anyone on the network can forge a DNS answer. A
peer looked up before capture started (or answered from your machine's cache), or
reached over encrypted DNS, shows only its address.
SNI inside QUIC is encrypted and is not read.

## Limits

- Tables are capped at 2,000 hosts and 6,000 flows; the view shows at most 500
  and 700. The header reports "over limit or lost".
- Replay assumes private addresses are local, so other private subnets reached
  through a router appear as extra LAN zones.
- Wi-Fi monitor-mode (radiotap) captures are not supported. A feed or file in another link type than Ethernet, Linux "cooked" or raw IP is skipped.
- Large views are limited by the browser's graphics performance.
  The control room is much lighter than the observatory.

## Security and privacy

The stream shows your traffic metadata and, on `-listen`, has **no authentication**. Keep the
default loopback address, and use `-remote` (see above) to reach it from other devices. On loopback, foreign `Host` and `Origin` headers are
refused so that other web pages cannot read it. Anyone who can open the page can
also forget or rename devices, and read the stored history. Capture files can contain
sensitive data; none are included here.

## Tests

`scripts/check.sh` runs formatting, vet, tests and race tests (`--ui` also rebuilds
the frontend). Individually:

```sh
go test ./...
go test -race ./...
go test -run XXX -bench . ./internal/engine
go test -run XXX -fuzz=FuzzDecode -fuzztime=60s ./internal/dissect
cd ui && npm ci && npm run build      # rebuild the UI, then rebuild the binary
```

### What has been checked

- A 41 s, 3,428-packet IPv4 capture: frame, byte, per-host and per-conversation
  counts matched an independent Scapy parse.
- Live capture on a virtual machine's Ethernet interface and loopback.
- About 180,000 synthetic packets/s through the backend in real time, using under
  one 2.1 GHz core and about 23 MB (flow table full, excess counted).
- UI in headless Chromium, software rendering, 640×400: on the capture above
  about 14 fps with glow and trails, 36 without; about 4 to 5 fps on a stress
  scene (100 hosts, 5,000 packets/s). A GPU should do much better, unmeasured.

- Control room, same renderer: 60 fps on the capture at 640×400 and 1440×900;
  on the stress scene about 40 and 20 to 25 fps. At 1440×900 the observatory managed
  only about 3 fps in software, so it depends on a GPU.

- Alerts, in both themes, on a generated capture where two devices join late.
- Both themes in headless Chromium: the legend's highlighting, the icons, the
  shortened owner names and where the alerts sit.
- Service install and removal with stand-ins for `sudo`, `systemctl` and
  `notify-send`. Not yet run on a real systemd session or notification daemon, and
  the UI has not been tried in Firefox.
- Ownership with an npm mirror of the IPtoASN data (about 489,000 ranges, no
  country column): loads in under half a second using about 36 MB, and 400
  lookups matched a separate linear search.

- Timeline in both themes on a generated capture, and holding a live view on a
  virtual machine's interface. Compressed snapshots measured 17 to 39 KB each on
  synthetic traffic (12 to 250 LAN hosts), so 15 minutes is about 15 to 35 MB.
- Notifications and the install script against stand-ins for `notify-send`,
  `sudo` and `systemctl`.
- Hourly traffic and the three extra alerts: unit and race tests (counting, saving and
  reading back, each rule firing once and not when off, too little history, nights not
  listened to, the wording) and, in headless Chromium against generated traffic, the
  switches and the chart.
- Feed mode: unit tests (packets re-stamped on arrival, an ended feed reported, non-captures
  refused, `-local`) and the real program fed a paced generated capture on standard input,
  with the page showing the hosts.
- Ready-built programs: the release script run on a scratch copy (both programs built,
  listed, signed and verified), the real update code fetching them through a local stand-in
  for GitHub, and the install script's `-b` path run with stubbed privileges (an unusable
  program is refused and the old one kept).
- Updates: unit tests (version comparison, refusing wrong, altered, unsigned or incomplete
  releases, unsafe zip contents and non-https addresses, keeping the service's settings),
  and a rehearsal of the maintainer's release script followed by the real update code
  verifying its output through a local stand-in for GitHub.
- Remote access: unit tests (pairing once, expiry, rate limits, cookie handling and storage,
  revoking and cutting open streams, the certificate, the local-only pairing endpoints) and,
  against the real program, pairing with curl and in headless Chromium at phone size, the
  map streaming over HTTPS, unpairing, and the QR code read back by OpenCV.
- Since v0.1 was first built: remembered view settings and Restore defaults, pausing
  notifications, quiet hours (including across midnight and a clock change), the past-week
  grid (also after a restart), device notes, the stats panel, Export CSV (including text
  that starts like a formula), Save map as image in both themes, the Space key after dragging
  the timeline, notes in notifications, and the pending-update notice. These were run in
  headless Chromium against generated traffic and with unit and race tests.

### What has not
- The service on a real systemd session.
- A real notification being held back by a pause or quiet hours, and the version line of
  `doctor` against a real service (its pieces are tested).
- Firefox, for anything above.
- A real router as the feed source, and the arm64 program on real ARM hardware.
- Updating against real GitHub: nothing was published when this was written, so the
  download, the install script run by `wirewake update` and the service restart are untested
  end to end.
- Remote access from a real phone: the camera scan, a real phone's certificate warning,
  and a different address after a DHCP change.

- Real hardware, Wi-Fi, VPN/tunnel interfaces or promiscuous mode.
- A GPU-backed browser.
- IPv6, mDNS, LLDP, CDP and DHCP against real-world captures.
- The timeline over a long session on real hardware, and in Firefox.
- The file downloaded directly from iptoasn.com.
- macOS and Windows live capture (not implemented).
