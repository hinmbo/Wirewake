# Changes

## 0.4

- **Alert history.** Every alert is written to `~/.config/wirewake/alerts.txt` (kept 90 days,
  at most 5000), whatever the notification, pause and quiet-hours settings. The page has an
  **Alert history** section with search, Export CSV and Clear. Live capture only.
- **Programs, kept.** Wirewake now remembers each program's traffic by the hour for a week
  (`~/.config/wirewake/programs.txt`), and the Programs panel lists the busiest of the past
  7 days under the live ones.
- **New-program alert** (off until ticked). A program that has never used the network before
  raises an alert, after a first day of learning which programs are normal.
- `scripts/release.sh --publish` pushes, tags and creates the GitHub release in one go,
  with this version's part of the changelog as the notes. It asks first.

## 0.3

- **Private addresses.** A new private MAC whose hostname matches an earlier device that has
  gone quiet is flagged, with a **Same device as ...** button that joins the two (name, watch,
  note, tags, first-seen date and history move over). Never automatic.
- **Programs here.** On Linux with live capture, the left panel shows which of your programs
  are using the network, with a filter on the map and a row in each host's details.
  `-programs=false` turns it off.
- **Old devices tidy themselves.** A device not heard for 90 days (`-forget-days`, 0 to keep
  all) is dropped unless you named, watched, noted or tagged it.
- A GitHub Actions workflow runs the checks on every push and pull request.

## 0.2

- Experimental: watch a router with `-feed -` reads a capture streamed from `tcpdump` over ssh as live traffic,
  with `-local` to name your networks. It needs no special permission, and a recipe (and a
  service file that reconnects) is in the README.
- Releases carry ready-built programs for x86-64 and ARM64 Linux, so a first install and
  `wirewake update` no longer need Go. The install script has `-b` for this.

## 0.1

The first numbered version.

- Passive live map from a Linux interface, a capture file or generated traffic, in a 3D
  observatory or a flat control room.
- A timeline over the last minutes, with pause, play and speed, and a live indicator.
- New-device and returning-device alerts, watching a device, and desktop notifications
  from the service itself (click one to open Wirewake on that device).
- One device list per network, found from the router, with names that follow a device.
- Who owns external addresses, and host names from DNS answers and TLS names (optional).
- The past week of each device, as a grid, and its traffic by the hour.
- Three optional extra alerts: a new device sending a lot, a watched device far busier than
  usual, a usually quiet device active overnight.
- View settings that are remembered, with Restore defaults.
- On a touchscreen, scrolling a list no longer selects what the finger started on; a tap does.
- `wirewake update`, and an optional daily check for newer releases (`-check-updates`, off by
  default). Releases are installed only if signed with the project's key.
- Optional remote access (`-remote`, install script `-r`): HTTPS with its own certificate,
  one-time pairing by QR code or link, paired devices that can be unpaired, rate limits.
- Pause notifications for an hour or until morning, and daily quiet hours.
- Device notes and tags (filter by tag, silence notifications by tag), Export and Import CSV, Save map as image, and a panel of live numbers.
- A Help card, the version in it, `wirewake doctor`, a grouped `-help`, and a notice when
  an installed update has not been restarted.
- `scripts/install-service.sh` and `scripts/uninstall-service.sh`.
