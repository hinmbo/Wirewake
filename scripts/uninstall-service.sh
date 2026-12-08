#!/bin/sh
# Remove the Wirewake service and its program. Your saved devices and owner
# data are left alone, so that installing again picks up where you stopped.
set -eu
systemctl --user disable --now wirewake.service 2>/dev/null || true
rm -f "$HOME/.config/systemd/user/wirewake.service" "$HOME/.local/bin/wirewake"
systemctl --user daemon-reload
cat <<DONE
Removed the Wirewake service and its program.

Kept, in case you install again:
  ~/.config/wirewake        saved networks, devices and names
  ~/.local/share/wirewake   the owner data, if you added any

To delete those as well:    rm -r ~/.config/wirewake ~/.local/share/wirewake
DONE
