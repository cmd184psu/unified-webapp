import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { RoomSocketStatus } from "../api/client";
import type { Message } from "../api/types";
import { formatTime } from "../util/format";

export function MessageFeed({
  messages,
  roomName,
  status,
  onRetry,
}: {
  messages: Message[];
  roomName: string;
  status: RoomSocketStatus;
  onRetry: () => void;
}) {
  const listRef = useRef<HTMLDivElement>(null);
  const [pinned, setPinned] = useState(true);
  const [hasBelow, setHasBelow] = useState(false);
  const prevRoom = useRef(roomName);

  const atBottom = () => {
    const el = listRef.current;
    if (!el) return true;
    return el.scrollHeight - el.scrollTop - el.clientHeight < 60;
  };

  const scrollToBottom = () => {
    const el = listRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  };

  // Reset to the bottom (and re-pin) whenever the room changes.
  useLayoutEffect(() => {
    if (prevRoom.current !== roomName) {
      prevRoom.current = roomName;
      setPinned(true);
    }
  }, [roomName]);

  // Auto-scroll only when the user is pinned near the bottom; otherwise surface
  // a "jump to latest" pill so new messages don't yank them away.
  useEffect(() => {
    if (pinned) {
      scrollToBottom();
      setHasBelow(false);
    } else {
      setHasBelow(true);
    }
  }, [messages, pinned]);

  const handleScroll = () => {
    const bottom = atBottom();
    setPinned(bottom);
    if (bottom) setHasBelow(false);
  };

  const jumpToLatest = () => {
    setPinned(true);
    scrollToBottom();
    setHasBelow(false);
  };

  return (
    <div className="main-pane">
      <div className="main-pane-header">{roomName}</div>
      {status !== "connected" && (
        <div className="conn-banner">
          <span>
            {status === "connecting"
              ? "Connecting to live updates…"
              : "Live updates disconnected — messages may be stale."}
          </span>
          <button type="button" className="conn-retry" onClick={onRetry}>
            Retry
          </button>
        </div>
      )}
      <div className="message-list" ref={listRef} onScroll={handleScroll}>
        {messages.length === 0 ? (
          <div className="empty">No messages yet.</div>
        ) : (
          messages.map((m) =>
            m.kind && m.kind.startsWith("task_") ? (
              <div
                className={`task-card task-card-${m.kind.slice("task_".length)}`}
                key={m.id}
              >
                <span className="timestamp">{formatTime(m.timestamp)}</span>
                {m.taskId && <span className="task-badge">{m.taskId}</span>}
                <span className="task-card-content">{m.content}</span>
                {m.callsign && <span className="task-actor">— {m.callsign}</span>}
                {m.keyId && (
                  <span
                    className="task-key"
                    title={`authorized by shared key ${m.keyId} — the callsign is unenforced; this key ID is the audit anchor`}
                  >
                    key:{m.keyId.slice(0, 8)}
                  </span>
                )}
              </div>
            ) : (
              <div
                className={`message${m.to && m.to.toLowerCase() !== "everyone" ? " directed-msg" : ""}`}
                key={m.id}
              >
                <span className="timestamp">{formatTime(m.timestamp)}</span>
                <span className="callsign">{m.callsign}</span>
                {m.to && <span className="directed">@{m.to}</span>}
                <span className="content">{m.content}</span>
              </div>
            ),
          )
        )}
      </div>
      {hasBelow && (
        <button type="button" className="jump-latest" onClick={jumpToLatest}>
          ↓ Jump to latest
        </button>
      )}
    </div>
  );
}
