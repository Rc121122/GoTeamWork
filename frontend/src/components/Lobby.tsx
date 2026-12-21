import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { backend, errorText } from "../api/backend";
import { useAppEvent, useHostEvent } from "../api/events";
import type { Room, User } from "../api/types";
import { useShortcuts } from "../hooks/shortcuts";
import { useToast } from "./Toasts";
import { SkeletonRows } from "./Loaders";

interface Props {
  me: User;
  onEnterRoom: (room: Room) => void;
  onInviteSent: (expiresAt: number, name: string) => void;
}

/** Rooms and people on the host. Updates from events, no polling. */
export default function Lobby({ me, onEnterRoom, onInviteSent }: Props) {
  const toast = useToast();
  const [rooms, setRooms] = useState<Room[]>([]);
  const [users, setUsers] = useState<User[]>([]);
  const [newRoom, setNewRoom] = useState("");
  const [requested, setRequested] = useState<Set<string>>(new Set());
  const [loaded, setLoaded] = useState(false);
  const createRef = useRef<HTMLInputElement>(null);

  const refresh = useCallback(async () => {
    try {
      const [r, u] = await Promise.all([backend.rooms(), backend.users()]);
      setRooms(r);
      setUsers(u);
    } catch (err) {
      toast(errorText(err), "error");
    } finally {
      setLoaded(true);
    }
  }, [toast]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  // Refetch on any change; a burst of events causes one refresh.
  const timer = useRef<number>();
  const soon = () => {
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => void refresh(), 120);
  };
  useHostEvent(["user_created", "user_online", "user_offline", "room_created", "room_updated", "room_deleted"], soon);
  useAppEvent("gtw:connection", (s) => s.state === "online" && soon());

  useShortcuts([{ combo: "mod+n", label: "New room", run: () => createRef.current?.focus() }]);

  const create = async (e: FormEvent) => {
    e.preventDefault();
    try {
      const room = await backend.createRoom(newRoom);
      setNewRoom("");
      onEnterRoom(room);
    } catch (err) {
      toast(errorText(err), "error");
    }
  };

  const enter = async (room: Room) => {
    const allowed = room.ownerId === me.id || room.approvedUserIds.includes(me.id);
    try {
      if (allowed) {
        onEnterRoom(await backend.joinRoom(room.id));
      } else {
        await backend.requestJoin(room.id);
        setRequested((s) => new Set(s).add(room.id));
        toast(`Asked to join ${room.name}. You'll get in when the owner approves.`, "success");
      }
    } catch (err) {
      toast(errorText(err), "error");
    }
  };

  const invite = async (u: User) => {
    try {
      const inv = await backend.invite(u.id);
      onInviteSent(inv.expiresAt, u.name);
    } catch (err) {
      toast(errorText(err), "error");
    }
  };

  const others = users.filter((u) => u.id !== me.id);
  const nameOf = (id: string) => users.find((u) => u.id === id)?.name ?? "someone";

  return (
    <div className="lobby">
      <section className="panel">
        <div className="panel-head">
          <h2>Rooms</h2>
          <form className="inline-form" onSubmit={create}>
            <input ref={createRef} value={newRoom} onChange={(e) => setNewRoom(e.target.value)} placeholder="New room name" maxLength={64} />
            <button type="submit" className="primary">Create</button>
          </form>
        </div>
        <div className="list">
          {!loaded && <SkeletonRows rows={3} label="Loading rooms" />}
          {loaded && rooms.length === 0 && <p className="empty">No rooms yet. Create one, or invite someone and a room is made for you both.</p>}
          {rooms.map((r) => {
            const allowed = r.ownerId === me.id || r.approvedUserIds.includes(me.id);
            return (
              <div key={r.id} className="row">
                <div className="row-main">
                  <span className="row-title">{r.name}</span>
                  <span className="muted small">
                    {r.userIds.length} {r.userIds.length === 1 ? "person" : "people"} · owner {r.ownerId === me.id ? "you" : nameOf(r.ownerId)}
                  </span>
                </div>
                <button className={allowed ? "primary" : "secondary"} onClick={() => void enter(r)} disabled={requested.has(r.id)}>
                  {allowed ? "Enter" : requested.has(r.id) ? "Asked" : "Ask to join"}
                </button>
              </div>
            );
          })}
        </div>
      </section>

      <section className="panel">
        <div className="panel-head">
          <h2>People</h2>
          <span className="muted small">{others.filter((u) => u.isOnline).length} online</span>
        </div>
        <div className="list">
          {!loaded && <SkeletonRows rows={2} label="Loading people" />}
          {loaded && others.length === 0 && <p className="empty">Nobody else is here yet. Share the host's join code to invite people.</p>}
          {others.map((u) => (
            <div key={u.id} className="row">
              <div className="row-main">
                <span className="row-title">
                  <span className={`presence ${u.isOnline ? "on" : ""}`} aria-label={u.isOnline ? "online" : "offline"} />
                  {u.name}
                </span>
                <span className="muted small">{u.roomId ? "In a room" : u.isOnline ? "Available" : "Offline"}</span>
              </div>
              {!u.roomId && u.isOnline && (
                <button className="secondary" onClick={() => void invite(u)}>Invite</button>
              )}
            </div>
          ))}
        </div>
      </section>
    </div>
  );
}
