#!/bin/sh
# Install or update Wirewake as a systemd user service that starts when you
# log in. Run it as yourself, not with sudo; it asks for sudo once, to allow
# packet capture. Running it again from a newer folder updates the program and
# keeps your saved devices.
set -eu

usage() {
	echo "usage: $0 [-i interface] [-a ip2asn-combined.tsv.gz] [-n] [-r port] [-u] [-b prebuilt-binary]" >&2
	echo "  -i  the network interface to watch (default: the one you are online with)" >&2
	echo "  -a  an IPtoASN file, to name who owns external addresses" >&2
	echo "  -n  name external hosts from DNS answers and TLS server names" >&2
	echo "  -b  install this ready-built wirewake binary instead of building one (no Go needed)" >&2
	echo "  -u  once a day, ask GitHub whether a newer release exists (the only thing that goes online)" >&2
	echo "  -r  also let paired phones and computers in over HTTPS on this port, such as 8443" >&2
	exit 2
}
iface="" asn="" names="" remote="" checks="" prebuilt=""
while getopts i:a:nr:ub:h opt; do
	case $opt in
	i) iface=$OPTARG ;;
	a) asn=$OPTARG ;;
	n) names=" -names" ;;
	u) checks=" -check-updates" ;;
	b) prebuilt=$OPTARG ;;
	r) case $OPTARG in "" | *[!0-9]*) echo "-r needs a port number, such as 8443." >&2; exit 2 ;; esac; remote=" -remote $OPTARG" ;;
	*) usage ;;
	esac
done
[ "$(id -u)" != 0 ] || { echo "Run this as your own user, without sudo. It asks for sudo itself when needed." >&2; exit 1; }
# Relative -a paths are relative to where you ran this from.
case $asn in "" | /*) ;; *) asn=$PWD/$asn ;; esac
case $prebuilt in "" | /*) ;; *) prebuilt=$PWD/$prebuilt ;; esac
cd "$(dirname "$0")/.."

[ -n "$iface" ] || iface=$(awk '$2 == "00000000" { print $1; exit }' /proc/net/route)
case $iface in
"" | *[!A-Za-z0-9_.:-]*) echo "Could not tell which network interface to watch. Connect first, or pass one with -i (see: ip link)." >&2; exit 1 ;;
esac
[ -e "/sys/class/net/$iface" ] || { echo "There is no network interface called $iface (see: ip link)." >&2; exit 1; }
command -v notify-send >/dev/null || { echo "notify-send is missing, and it is needed for desktop notifications." >&2; echo "Install libnotify first (Arch: sudo pacman -S libnotify), then run this again." >&2; exit 1; }
[ -z "$asn" ] || [ -r "$asn" ] || { echo "Cannot read $asn." >&2; exit 1; }

bin=$HOME/.local/bin/wirewake
data=$HOME/.local/share/wirewake
unit=$HOME/.config/systemd/user/wirewake.service

before=""
[ ! -x "$bin" ] || before=$("$bin" -version 2>/dev/null | awk '{ print $2 }') || before=""

mkdir -p "$HOME/.local/bin" "$data" "$(dirname "$unit")"
if [ -n "$prebuilt" ]; then
	[ -f "$prebuilt" ] || { echo "Cannot read $prebuilt." >&2; exit 1; }
	cp "$prebuilt" "$bin.new"
	chmod 700 "$bin.new"
	"$bin.new" -version >/dev/null 2>&1 || { rm -f "$bin.new"; echo "$prebuilt does not run on this computer (wrong architecture?)." >&2; exit 1; }
	echo "Installing the ready-built Wirewake..."
else
	command -v go >/dev/null || { echo "Go is needed to build Wirewake (1.22 or newer). Install it, or use a ready-built binary from the release page with -b." >&2; exit 1; }
	echo "Building Wirewake..."
	go build -o "$bin.new" ./cmd/wirewake
fi
# Only you may run it, since it is about to be allowed to capture packets.
chmod 700 "$bin.new"
mv "$bin.new" "$bin"
echo "Allowing Wirewake to capture packets without running as root (asks for sudo once)..."
sudo setcap cap_net_raw+ep "$bin"

[ -z "$asn" ] || cp "$asn" "$data/ip2asn.db"
owners=""
[ ! -f "$data/ip2asn.db" ] || owners=" -asn %h/.local/share/wirewake/ip2asn.db"

# Adding NoNewPrivileges or sandboxing options here would stop the capture
# permission from applying in a user service.
cat >"$unit" <<UNIT
[Unit]
Description=Wirewake: Passive Live Network Map
StartLimitIntervalSec=0

[Service]
ExecStart=%h/.local/bin/wirewake -iface $iface -notify$owners$names$remote$checks
Restart=on-failure
RestartSec=10

[Install]
WantedBy=default.target
UNIT

systemctl --user daemon-reload
systemctl --user enable wirewake.service
systemctl --user restart wirewake.service

after=$("$bin" -version | awk '{ print $2 }')
if [ -z "$before" ]; then what="Installed Wirewake v$after"
elif [ "$before" = "$after" ]; then what="Reinstalled Wirewake v$after"
else what="Updated Wirewake from v$before to v$after"; fi

url=http://127.0.0.1:8080
shown=$url
# In a terminal that understands it, the address becomes a link to click.
if [ -t 1 ]; then shown=$(printf '\033]8;;%s\033\\%s\033]8;;\033\\' "$url" "$url"); fi

cat <<DONE

$what. It is watching $iface and starts when you log in.

  Open        $shown
  Check up    ~/.local/bin/wirewake doctor
  Log         journalctl --user -u wirewake -f
  Stop        systemctl --user stop wirewake    (do this before running it by hand)
  Update      ~/.local/bin/wirewake update    (or run this script again from a newer folder)
  Remove      scripts/uninstall-service.sh

Your saved devices stay in ~/.config/wirewake.
DONE
sleep 1 # let it start listening
"$bin" doctor -iface "$iface" | sed 's/^/  /' || true

# Offer to open it, only to someone sitting at a terminal.
if [ -t 0 ] && [ -t 1 ] && command -v xdg-open >/dev/null 2>&1; then
	printf '\nOpen Wirewake now? [y/N] '
	read -r answer || answer=n
	case $answer in
	[yY]*) xdg-open "$url" >/dev/null 2>&1 & ;;
	esac
fi
