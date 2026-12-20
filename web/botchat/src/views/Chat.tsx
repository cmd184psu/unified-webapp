import { useEffect, useRef, useState } from "react";
import {
  deleteRoom,
  fetchRoomHistory,
  fetchRooms,
  openRoomSocket,
  type RoomSocketStatus,
} from "../api/client";
import type { Message, Room } from "../api/types";
import { MessageFeed } from "../components/MessageFeed";
import { RoomList } from "../components/RoomList";

// mergeMessages folds incoming messages into an existing list, deduping by id
// and keeping the result sorted by seq. This lets the WebSocket stream and the
// authoritative REST history reconcile without duplicates or ordering gaps.
function mergeMessages(existing: Message[], incoming: Message[]): Message[] {
  if (incoming.length === 0) return existing;
  const byId = new Map<string, Message>();
  for (const m of existing) byId.set(m.id, m);
  for (const m of incoming) byId.set(m.id, m);
  return Array.from(byId.values()).sort((a, b) => a.seq - b.seq);
}

export function Chat() {
  const [rooms, setRooms] = useState<Room[]>([]);
  const [selectedRoomId, setSelectedRoomId] = useState("global");
  const [messages, setMessages] = useState<Map<string, Message[]>>(new Map());
  const [status, setStatus] = useState<RoomSocketStatus>("connecting");
  const cleanupRef = useRef<(() => void) | null>(null);
  const selectedRef = useRef(selectedRoomId);
  selectedRef.current = selectedRoomId;

  const loadRooms = () => {
    fetchRooms()
      .then(setRooms)
      .catch(() => setRooms([]));
  };

  useEffect(() => {
    loadRooms();
  }, []);

  const applyMessages = (roomId: string, incoming: Message[]) => {
    setMessages((prev) => {
      const next = new Map(prev);
      next.set(roomId, mergeMessages(next.get(roomId) ?? [], incoming));
      return next;
    });
  };

  // loadHistory pulls the authoritative REST history for a room and merges it in.
  // Used on room select and on every (re)connect to reconcile anything the socket
  // may have missed while it was down.
  const loadHistory = (roomId: string) => {
    fetchRoomHistory(roomId)
      .then((r) => applyMessages(roomId, r.messages))
      .catch(() => {
        /* leave existing messages in place */
      });
  };

  useEffect(() => {
    const roomId = selectedRoomId;
    loadHistory(roomId);
    cleanupRef.current?.();
    cleanupRef.current = openRoomSocket(roomId, {
      onMessage: (message) => applyMessages(message.roomId, [message]),
      onRoomDeleted: (deleted) => {
        if (deleted === selectedRef.current) setSelectedRoomId("global");
        loadRooms();
      },
      onStatus: (s) => {
        setStatus(s);
        if (s === "connected") loadHistory(roomId);
      },
    });
    return () => {
      cleanupRef.current?.();
      cleanupRef.current = null;
    };
  }, [selectedRoomId]);

  const handleDeleteRoom = (roomId: string) => {
    deleteRoom(roomId)
      .then(() => {
        if (roomId === selectedRoomId) setSelectedRoomId("global");
        loadRooms();
      })
      .catch(() => {
        /* ignore */
      });
  };

  const currentRoom = rooms.find((r) => r.id === selectedRoomId);
  const currentMessages = messages.get(selectedRoomId) ?? [];

  return (
    <div className="app-body">
      <RoomList
        rooms={rooms}
        selectedId={selectedRoomId}
        onSelect={setSelectedRoomId}
        onDelete={handleDeleteRoom}
      />
      <MessageFeed
        messages={currentMessages}
        roomName={currentRoom?.name ?? selectedRoomId}
        status={status}
        onRetry={() => loadHistory(selectedRoomId)}
      />
    </div>
  );
}
