import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { backend, errorText } from "../api/backend";
import { useAppEvent, useHostEvent } from "../api/events";
import type { Entry, MembershipPayload, Room, RoomRef, TransferState, User } from "../api/types";
import { isShared } from "../api/types";
import { formatCombo, useShortcuts } from "../hooks/shortcuts";
import EntryCard from "./EntryCard";
import { InvitePicker } from "./Modals";
import { useToast } from "./Toasts";
import { Skeleton } from "./Loaders";

interface Props {
  me: User;
  room: Room;
  onRoomChange: (room: Room) => void;
  onLeft: () => void;
}

/** A room: chat on the left, shared items on the right. */
export default function RoomView({ me, room, onRoomChange, onLeft }: Props) {
  const toast = useToast();
  const [entries, setEntries] = useState<Entry[]>([]);
  const [draft, setDraft] = useState("");
  const [transfers, setTransfers] = useState<Record<string, TransferState>>({});
  const [inviting, setInviting] = useState(false);
  const [users, setUsers] = useState<User[]>([]);
  const [loaded, setLoaded] = useState(false);
  const chatEnd = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLTextAreaElement>(null);
  const lastHash = useRef("");

  const upsert = useCallback((e: Entry) => {
    setEntries((list) => {
      const i = list.findIndex((x) => x.id === e.id);
      if (i === -1) return [...list, e];
      const next = list.slice();
      next[i] = e;
      return next;
    });
  }, []);

  const load = useCallback(async (after = "") => {
    try {
      const list = await backend.timeline(room.id, after);
      if (after) list.forEach(upsert);
      else setEntries(list);
      if (list.length) lastHash.current = list[list.length - 1].hash;
    } catch (err) {
      toast(errorText(err), "error");
    } finally {
      setLoaded(true);
    }
  }, [room.id, toast, upsert]);

  useEffect(() => {
    lastHash.current = "";
    setLoaded(false);
    void load();
    backend.users().then(setUsers).catch(() => {});
  }, [load]);

  // Live updates.
  useHostEvent<Entry>(["entry_added", "entry_updated"], (e) => {
    if (e.roomId !== room.id) return;
    upsert(e);
    lastHash.current = e.hash || lastHash.current;
  });
  useHostEvent<MembershipPayload>(["user_joined", "user_left"], (p, type) => {
    if (p.roomId !== room.id) return;
    if (p.userId !== me.id) toast(`${p.userName} ${type === "user_joined" ? "joined" : "left"}`);
    backend.rooms().then((rs) => {
      const r = rs.find((x) => x.id === room.id);
      if (r) onRoomChange(r);
    }).catch(() => {});
    backend.users().then(setUsers).catch(() => {});
  });
  useHostEvent<RoomRef>(["room_deleted"], (p) => p.roomId === room.id && onLeft());
  // After a reconnect, fetch only what we missed.
  useAppEvent("gtw:connection", (s) => s.state === "online" && void load(lastHash.current));
  useAppEvent("gtw:transfer", (t) => setTransfers((all) => ({ ...all, [`${t.direction}:${t.entryId}`]: t })));

  const chats = useMemo(() => entries.filter((e) => e.kind === "chat"), [entries]);
  const shared = useMemo(() => entries.filter(isShared).slice().reverse(), [entries]);

  useEffect(() => {
    chatEnd.current?.scrollIntoView({ behavior: "smooth", block: "end" });
  }, [chats.length]);

  const send = async () => {
    const text = draft.trim();
    if (!text) return;
    try {
      upsert(await backend.sendChat(room.id, text));
      setDraft("");
    } catch (err) {
      toast(errorText(err), "error");
    }
  };

  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      void send();
    }
  };

  const act = (fn: () => Promise<unknown>, ok?: string) => async () => {
    try {
      const r = await fn();
      if (r && typeof r === "object" && "id" in r) upsert(r as Entry);
      if (ok) toast(ok, "success");
    } catch (err) {
      toast(errorText(err), "error");
    }
  };

  const shareClipboard = act(() => backend.shareClipboard(), "Clipboard shared");
  const shareFiles = act(async () => backend.pickAndShareFiles());
  const leave = async () => {
    try {
      await backend.leaveRoom();
    } catch (err) {
      toast(errorText(err), "error");
    }
    onLeft();
  };

  useShortcuts([
    { combo: "mod+shift+c", label: "Share clipboard", run: () => void shareClipboard() },
    { combo: "mod+o", label: "Share files", run: () => void shareFiles() },
    { combo: "mod+i", label: "Invite", run: () => setInviting(true) },
    { combo: "/", label: "Focus chat", run: () => input.current?.focus() },
  ], !inviting);

  const members = users.filter((u) => room.userIds.includes(u.id));

  return (
    <div className="room">
      <div className="room-head">
        <div>
          <h2>{room.name}</h2>
          <span className="muted small">
            {members.map((m) => (m.id === me.id ? "You" : m.name)).join(", ") || `${room.userIds.length} people`}
          </span>
        </div>
        <div className="toolbar">
          <button className="secondary" onClick={() => void shareClipboard()} title={formatCombo("mod+shift+c")}>Share clipboard</button>
          <button className="secondary" onClick={() => void backend.showPicker()} title="Pick a team item to paste">Team clipboard</button>
          <button className="secondary" onClick={() => void shareFiles()} title={formatCombo("mod+o")}>Share files</button>
          <button className="secondary" onClick={() => setInviting(true)} title={formatCombo("mod+i")}>Invite</button>
          <button className="ghost" onClick={() => void leave()}>Leave</button>
        </div>
      </div>

      <div className="room-body">
        <section className="panel chat" aria-label="Chat">
          <div className="chat-list">
            {!loaded && (
              <div className="ld-chat" role="status" aria-label="Loading messages">
                <Skeleton width="52%" height={30} />
                <Skeleton width="38%" height={30} style={{ alignSelf: "flex-end" }} />
                <Skeleton width="45%" height={30} />
              </div>
            )}
            {loaded && chats.length === 0 && <p className="empty">Say hello. Press {formatCombo("/")} to jump here.</p>}
            {chats.map((c) => (
              <div key={c.id} className={`bubble ${c.userId === me.id ? "me" : ""}`}>
                {c.userId !== me.id && <span className="bubble-author">{c.userName}</span>}
                <span className="bubble-text">{c.kind === "chat" ? c.body.text : ""}</span>
              </div>
            ))}
            <div ref={chatEnd} />
          </div>
          <div className="composer">
            <textarea
              ref={input}
              rows={1}
              value={draft}
              onChange={(e) => setDraft(e.target.value)}
              onKeyDown={onKey}
              placeholder="Message · Enter to send, Shift+Enter for a new line"
              maxLength={2000}
            />
            <button className="primary" onClick={() => void send()} disabled={!draft.trim()}>Send</button>
          </div>
        </section>

        <section className="panel shared" aria-label="Shared items">
          <div className="panel-head">
            <h3>Shared</h3>
            <span className="muted small">Drop files anywhere to share them</span>
          </div>
          <div className="shared-list">
            {!loaded && (
              <div className="ld-chat" role="status" aria-label="Loading shared items">
                <Skeleton height={86} />
                <Skeleton height={64} />
              </div>
            )}
            {loaded && shared.length === 0 && (
              <p className="empty">
                Copy something in any app and the gopher shares it here. You can also drop files on the window.
              </p>
            )}
            {shared.map((e) => (
              <EntryCard
                key={e.id}
                entry={e}
                mine={e.userId === me.id}
                upload={transfers[`upload:${e.id}`]}
                download={transfers[`download:${e.id}`]}
                onCopy={act(() => backend.copyEntry(room.id, e.id), "Copied to your clipboard")}
                onDownload={act(() => backend.download(e.id))}
                onCancel={() => void backend.cancelTransfer(e.id)}
                onReveal={(p) => void backend.revealPath(p).catch((err) => toast(errorText(err), "error"))}
                onRemove={act(() => backend.retractEntry(e.id), "Taken back")}
              />
            ))}
          </div>
        </section>
      </div>

      {inviting && <InvitePicker me={me} room={room} onClose={() => setInviting(false)} />}
    </div>
  );
}
