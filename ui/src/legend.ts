// What each figure on the map means. Clicking one highlights those hosts.
import { roleIcon } from "./icons";
import type { Filters } from "./scene3d";
import { roleName, type Snapshot } from "./types";

const ROLES = ["gateway", "dns", "lan_host", "mdns_chatter", "wan_peer", "multicast_group", "unknown"];

export class Legend {
  private rows = new Map<string, { button: HTMLButtonElement; count: HTMLElement }>();

  constructor(root: HTMLElement, private filters: Filters) {
    for (const role of ROLES) {
      const button = document.createElement("button"), name = document.createElement("span"), count = document.createElement("span");
      button.className = "item";
      button.title = `Highlight: ${roleName(role)}`;
      button.setAttribute("aria-pressed", "false");
      name.textContent = roleName(role);
      count.className = "muted";
      button.append(roleIcon(role), name, count);
      button.onclick = () => this.pick(filters.role === role ? null : role);
      this.rows.set(role, { button, count });
      root.append(button);
    }
    const spike = document.createElement("div"), name = document.createElement("span");
    spike.className = "item control-only";
    name.textContent = "Traffic spike";
    spike.append(roleIcon("spike"), name);
    root.append(spike);
  }

  pick(role: string | null) {
    this.filters.role = role;
    for (const [r, { button }] of this.rows) button.setAttribute("aria-pressed", String(r === role));
    // The same event the other filters send, so the tables follow at once.
    this.rows.get("gateway")!.button.dispatchEvent(new Event("change", { bubbles: true }));
  }

  render(s: Snapshot) {
    const totals = new Map<string, number>();
    for (const h of s.hosts) {
      const role = this.rows.has(h.role_hint) ? h.role_hint : "unknown";
      totals.set(role, (totals.get(role) ?? 0) + 1);
    }
    for (const [role, { button, count }] of this.rows) {
      const n = totals.get(role) ?? 0, active = this.filters.role === role;
      count.textContent = n ? String(n) : "";
      button.disabled = !n && !active;
      button.hidden = role === "unknown" && !n && !active;
    }
  }
}
