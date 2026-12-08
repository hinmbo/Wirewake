import type { Snapshot } from "./types";

export interface Client { send(cmd: string, value?: number, mac?: string, name?: string): void }

// Reconnects with capped backoff so restarting the Go process just works.
export function connect(onSnapshot: (s: Snapshot) => void, onState: (up: boolean) => void): Client {
  let socket: WebSocket | undefined;
  let delay = 500;
  const open = () => {
    const scheme = location.protocol === "https:" ? "wss" : "ws";
    socket = new WebSocket(`${scheme}://${location.host}/ws`);
    socket.onopen = () => { delay = 500; onState(true); };
    socket.onmessage = (e) => {
      const msg = JSON.parse(e.data as string) as Snapshot;
      if (msg.type === "snapshot") onSnapshot(msg);
    };
    socket.onclose = () => {
      onState(false);
      setTimeout(open, delay);
      delay = Math.min(delay * 2, 8000);
    };
  };
  open();
  return {
    send(cmd, value, mac, name) {
      if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ cmd, value, mac, name }));
    },
  };
}
