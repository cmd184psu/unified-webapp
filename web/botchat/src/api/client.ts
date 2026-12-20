import type {
  APIKey,
  Callsign,
  Message,
  MintKeyResponse,
  Plan,
  Room,
  Task,
  WSInboundMessage,
} from "./types";

export class AuthError extends Error {
  status: number;
  constructor(message: string, status: number) {
    super(message);
    this.name = "AuthError";
    this.status = status;
  }
}

async function request<T>(
  path: string,
  init?: RequestInit & { parse?: boolean },
): Promise<T> {
  const res = await fetch(path, {
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    ...init,
  });
  if (!res.ok) {
    let detail = res.statusText;
    try {
      const body = (await res.json()) as { error?: string };
      detail = body.error || detail;
    } catch {
      /* non-JSON error body */
    }
    throw new AuthError(detail, res.status);
  }
  if (init?.parse === false || res.status === 204) {
    return undefined as T;
  }
  return (await res.json()) as T;
}

export async function fetchRooms(): Promise<Room[]> {
  const r = await request<{ rooms: Room[] }>("/api/v1/rooms");
  return r.rooms;
}

export async function fetchKeys(): Promise<APIKey[]> {
  const r = await request<{ keys: APIKey[] }>("/api/admin/keys");
  return r.keys;
}

export function mintKey(name: string): Promise<MintKeyResponse> {
  return request<MintKeyResponse>("/api/admin/keys", {
    method: "POST",
    body: JSON.stringify({ name }),
  });
}

export function revokeKey(id: string): Promise<void> {
  return request<void>(`/api/admin/keys/${encodeURIComponent(id)}`, {
    method: "DELETE",
    parse: false,
  });
}

export async function fetchCallsigns(): Promise<Callsign[]> {
  const r = await request<{ callsigns: Callsign[] }>("/api/v1/callsigns");
  return r.callsigns;
}

export async function fetchTasks(): Promise<Task[]> {
  const r = await request<{ tasks: Task[] }>("/api/v1/tasks");
  return r.tasks;
}

export async function fetchPlans(roomId?: string): Promise<Plan[]> {
  const q = roomId ? `?roomId=${encodeURIComponent(roomId)}` : "";
  const r = await request<{ plans: Plan[] }>(`/api/v1/plans${q}`);
  return r.plans;
}

export async function fetchPlanTasks(planId: string): Promise<Task[]> {
  const r = await request<{ tasks: Task[] }>(
    `/api/v1/plans/${encodeURIComponent(planId)}/tasks`,
  );
  return r.tasks;
}

export async function fetchEligibleTasks(
  planId: string,
  callsign?: string,
): Promise<Task[]> {
  const q = callsign ? `?callsign=${encodeURIComponent(callsign)}` : "";
  const r = await request<{ tasks: Task[] }>(
    `/api/v1/plans/${encodeURIComponent(planId)}/eligible${q}`,
  );
  return r.tasks;
}

export function releaseCallsign(instanceId: string): Promise<void> {
  return request<void>("/api/admin/callsigns/release", {
    method: "POST",
    body: JSON.stringify({ instanceId }),
    parse: false,
  });
}

// fetchRoomHistory reads a room's message history over the session-authenticated
// operator endpoint (the browser holds a session cookie, not the shared API key).
// Pass the last-seen seq as `after` to fetch only newer messages.
export async function fetchRoomHistory(
  roomId: string,
  after?: number,
): Promise<{ messages: Message[]; cursor: number }> {
  const q = after && after > 0 ? `?after=${after}` : "";
  return request<{ messages: Message[]; cursor: number }>(
    `/api/admin/rooms/${encodeURIComponent(roomId)}/messages${q}`,
  );
}

// deleteRoom drops a leftover wave room via the operator endpoint. The global
// room is protected server-side.
export function deleteRoom(roomId: string): Promise<void> {
  return request<void>(`/api/admin/rooms/${encodeURIComponent(roomId)}`, {
    method: "DELETE",
    parse: false,
  });
}

export type RoomSocketStatus = "connecting" | "connected" | "disconnected";

export interface RoomSocketHandlers {
  onMessage: (message: Message) => void;
  onRoomDeleted: (roomId: string) => void;
  onStatus?: (status: RoomSocketStatus) => void;
}

// openRoomSocket opens a resilient WebSocket to a room. It auto-reconnects with
// exponential backoff (capped) on close/error and reports connection status so
// the UI can surface staleness and reconcile via REST on reconnect. Returns a
// disposer that closes the socket and cancels any pending reconnect.
export function openRoomSocket(
  roomId: string,
  handlers: RoomSocketHandlers,
): () => void {
  const protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
  const url = `${protocol}//${window.location.host}/api/v1/ws/${encodeURIComponent(roomId)}`;

  let socket: WebSocket | null = null;
  let closedByCaller = false;
  let retryDelay = 500;
  let retryTimer: ReturnType<typeof setTimeout> | null = null;

  const scheduleReconnect = () => {
    if (closedByCaller || retryTimer) return;
    handlers.onStatus?.("disconnected");
    retryTimer = setTimeout(() => {
      retryTimer = null;
      retryDelay = Math.min(retryDelay * 2, 15000);
      connect();
    }, retryDelay);
  };

  const connect = () => {
    if (closedByCaller) return;
    handlers.onStatus?.("connecting");
    socket = new WebSocket(url);

    socket.onopen = () => {
      retryDelay = 500;
      handlers.onStatus?.("connected");
    };

    socket.onmessage = (event) => {
      let parsed: WSInboundMessage;
      try {
        parsed = JSON.parse(event.data as string) as WSInboundMessage;
      } catch {
        return;
      }
      if (parsed.type === "message") {
        handlers.onMessage(parsed.message);
      } else if (parsed.type === "room_deleted") {
        handlers.onRoomDeleted(parsed.roomId);
      }
    };

    socket.onerror = () => {
      socket?.close();
    };

    socket.onclose = () => {
      if (!closedByCaller) scheduleReconnect();
    };
  };

  connect();

  return () => {
    closedByCaller = true;
    if (retryTimer) {
      clearTimeout(retryTimer);
      retryTimer = null;
    }
    socket?.close();
  };
}
