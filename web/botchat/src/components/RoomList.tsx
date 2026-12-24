import type { Room } from "../api/types";
import { useConfirm } from "./ConfirmDialog";

export function RoomList({
  rooms,
  selectedId,
  onSelect,
  onDelete,
}: {
  rooms: Room[];
  selectedId: string | null;
  onSelect: (id: string) => void;
  onDelete: (id: string) => void;
}) {
  const global = rooms.filter((r) => r.id === "global");
  const waves = rooms
    .filter((r) => r.id !== "global")
    .sort((a, b) => a.name.localeCompare(b.name));

  return (
    <nav className="sidebar">
      <div className="sidebar-title">Rooms</div>
      {global.map((r) => (
        <RoomItem
          key={r.id}
          room={r}
          active={r.id === selectedId}
          onSelect={onSelect}
        />
      ))}
      {waves.length > 0 && <div className="sidebar-title">Waves</div>}
      {waves.map((r) => (
        <RoomItem
          key={r.id}
          room={r}
          active={r.id === selectedId}
          onSelect={onSelect}
          onDelete={onDelete}
        />
      ))}
    </nav>
  );
}

function RoomItem({
  room,
  active,
  onSelect,
  onDelete,
}: {
  room: Room;
  active: boolean;
  onSelect: (id: string) => void;
  onDelete?: (id: string) => void;
}) {
  const confirm = useConfirm();

  const requestDelete = async () => {
    if (!onDelete) return;
    const ok = await confirm({
      title: "Drop room",
      message: `Drop room "${room.name}"? This cannot be undone.`,
      confirmLabel: "Drop room",
      danger: true,
    });
    if (ok) onDelete(room.id);
  };

  return (
    <button
      type="button"
      className={`room-item${active ? " active" : ""}`}
      onClick={() => onSelect(room.id)}
    >
      <span className="room-name">{room.name}</span>
      <span className="badge count">{room.messageCount}</span>
      {onDelete && (
        <span
          role="button"
          tabIndex={0}
          className="room-delete"
          title="Drop this room"
          onClick={(e) => {
            e.stopPropagation();
            void requestDelete();
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter" || e.key === " ") {
              e.stopPropagation();
              e.preventDefault();
              void requestDelete();
            }
          }}
        >
          ✕
        </span>
      )}
    </button>
  );
}
