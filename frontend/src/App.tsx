import { useCallback, useEffect, useState } from "react";
import { backend } from "./api/backend";
import { useAppEvent, useHostEvent } from "./api/events";
import type {
  ConnectionState,
  CopyMode,
  HostInfo,
  Invite,
  JoinRequestPayload,
  OverlayState,
  Room,
  SessionInfo,
} from "./api/types";
import HostPanel from "./components/HostPanel";
import HostSetup from "./components/HostSetup";
import JoinScreen from "./components/JoinScreen";
import Lobby from "./components/Lobby";
import { InvitePrompt, JoinRequestPrompt, Settings, ShortcutHelp, type ShortcutRow } from "./components/Modals";
import RoomView from "./components/RoomView";
import StartScreen from "./components/StartScreen";
import TitleBar from "./components/TitleBar";
import { useToast } from "./components/Toasts";
import { formatCombo, useShortcuts } from "./hooks/shortcuts";
import { Dots } from "./components/Loaders";
import Overlay from "./components/Overlay";

type Screen = "start" | "host-setup" | "join" | "lobby" | "room" | "host";

function storedCopyMode(): CopyMode {
  const v = localStorage.getItem("gtw.copy");
  if (v === "ask" || v === "off") return v;
  if (localStorage.getItem("gtw.hud") === "off") return "off"; // the old setting
  return "auto";
}

const SHORTCUTS: ShortcutRow[] = [
  { combo: "mod+1", label: "Lobby" },
  { combo: "mod+2", label: "Current room" },
  { combo: "mod+3", label: "Host panel (when hosting)" },
  { combo: "mod+n", label: "New room (in the lobby)" },
  { combo: "/", label: "Write a chat message" },
  { combo: "mod+shift+c", label: "Share your clipboard" },
  { combo: "mod+o", label: "Share files" },
  { combo: "mod+i", label: "Invite someone to the room" },
  { combo: "enter", label: "Accept / approve a prompt" },
  { combo: "escape", label: "Decline, close, go back" },
  { combo: "mod+,", label: "Settings" },
  { combo: "?", label: "This list" },
];

export default function App() {
  const toast = useToast();
  const [screen, setScreen] = useState<Screen>("start");
  const [session, setSession] = useState<SessionInfo | null>(null);
  const [host, setHost] = useState<HostInfo | null>(null);
  const [room, setRoom] = useState<Room | null>(null);
  const [conn, setConn] = useState<ConnectionState>({ state: "offline" });
  const [invites, setInvites] = useState<Invite[]>([]);
  const [requests, setRequests] = useState<JoinRequestPayload[]>([]);
  const [overlay, setOverlay] = useState<OverlayState>({ mode: "none", shortcut: "" });
  const [copyMode, setCopyModeState] = useState<CopyMode>(storedCopyMode);
  const [showHelp, setShowHelp] = useState(false);
  const [showSettings, setShowSettings] = useState(false);

  // --- session lifecycle ---------------------------------------------------

  const onJoined = (s: SessionInfo) => {
    setSession(s);
    setConn({ state: "online" });
    setScreen("lobby");
  };

  const enterRoom = (r: Room) => {
    setRoom(r);
    setScreen("room");
  };

  const leftRoom = useCallback(() => {
    setRoom(null);
    setScreen("lobby");
  }, []);

  const disconnect = async () => {
    if (host) {
      await backend.stopHost();
      setHost(null);
    } else {
      await backend.disconnect();
    }
    setSession(null);
    setRoom(null);
    setScreen("start");
  };

  // --- events ----------------------------------------------------------------

  useAppEvent("gtw:connection", (s) => {
    setConn(s);
    if (s.state === "offline" && s.message) {
      toast(s.message, "error");
      setSession(null);
      setRoom(null);
      setScreen("start");
    }
  });
  useAppEvent("gtw:notice", (n) => toast(n.message, n.level === "error" ? "error" : "info"));
  useHostEvent<Invite>(["user_invited"], (inv) => setInvites((q) => [...q, inv]));
  useHostEvent<Invite>(["invite_declined"], () => toast("Your invite was declined", "info"));
  useHostEvent<JoinRequestPayload>(["join_request"], (r) => setRequests((q) => [...q, r]));
  useHostEvent<{ userId: string; roomId: string }>(["user_joined"], (p) => {
    // An invite we sent was accepted, or a request approved: follow into the room.
    if (!session || p.userId !== session.user.id || room?.id === p.roomId) return;
    backend.rooms().then((rs) => {
      const r = rs.find((x) => x.id === p.roomId);
      if (r) enterRoom(r);
    }).catch(() => {});
  });

  // --- the clipboard gopher ---------------------------------------------------

  useEffect(() => {
    void backend.setCopyMode(copyMode);
  }, [copyMode]);
  const setCopyMode = (m: CopyMode) => {
    localStorage.setItem("gtw.copy", m);
    setCopyModeState(m);
  };

  // Copies made inside the app (a join code, a message) are not shares.
  useEffect(() => {
    const focus = () => void backend.setWindowFocused(true);
    const blur = () => void backend.setWindowFocused(false);
    window.addEventListener("focus", focus);
    window.addEventListener("blur", blur);
    void backend.setWindowFocused(document.hasFocus());
    return () => {
      window.removeEventListener("focus", focus);
      window.removeEventListener("blur", blur);
    };
  }, []);

  useAppEvent("gtw:overlay", (st) => setOverlay(st));
  useEffect(() => {
    document.documentElement.classList.toggle("overlay", overlay.mode !== "none");
  }, [overlay.mode]);

  // --- shortcuts -------------------------------------------------------------

  const connected = !!session;
  useShortcuts([
    { combo: "?", label: "Shortcuts", run: () => setShowHelp((v) => !v) },
    { combo: "mod+,", label: "Settings", run: () => setShowSettings(true) },
    { combo: "mod+1", label: "Lobby", run: () => connected && setScreen("lobby") },
    { combo: "mod+2", label: "Room", run: () => room && setScreen("room") },
    { combo: "mod+3", label: "Host", run: () => host && setScreen("host") },
  ], overlay.mode === "none" && !showHelp && !showSettings && invites.length === 0 && requests.length === 0);

  // --- render ----------------------------------------------------------------

  const status = session
    ? conn.state === "online"
      ? { label: session.isHost ? "Hosting" : session.internet ? `${session.serverName} · internet` : session.serverName, tone: "ok" as const }
      : conn.state === "reconnecting"
        ? { label: "Reconnecting", tone: "warn" as const }
        : { label: "Offline", tone: "off" as const }
    : undefined;

  return (
    <>
    <div className="app" style={{ ["--wails-drop-target" as string]: "drop" }}>
      <TitleBar title="GoTeamWork" status={status} />
      <div className="layout">
        {session && (
          <nav className="sidebar" aria-label="Main">
            <button className={screen === "lobby" ? "active" : ""} onClick={() => setScreen("lobby")} title={formatCombo("mod+1")}>Lobby</button>
            {room && (
              <button className={screen === "room" ? "active" : ""} onClick={() => setScreen("room")} title={formatCombo("mod+2")}>
                # {room.name}
              </button>
            )}
            {host && (
              <button className={screen === "host" ? "active" : ""} onClick={() => setScreen("host")} title={formatCombo("mod+3")}>
                Host · code
              </button>
            )}
            <div className="sidebar-spacer" />
            <div className="sidebar-me">
              <span className="presence on" />
              {session.user.name}
            </div>
            <button onClick={() => setShowSettings(true)} title={formatCombo("mod+,")}>Settings</button>
            <button onClick={() => setShowHelp(true)} title="?">Shortcuts <kbd>?</kbd></button>
            <button className="danger-text" onClick={() => void disconnect()}>{host ? "Stop hosting" : "Disconnect"}</button>
          </nav>
        )}
        <main className="main">
          {conn.state === "reconnecting" && (
            <div className="banner ld-busy" role="status">
              <Dots size={4} />
              {conn.message ?? "Reconnecting…"}
            </div>
          )}
          {screen === "start" && <StartScreen onHost={() => setScreen("host-setup")} onJoin={() => setScreen("join")} />}
          {screen === "host-setup" && (
            <HostSetup
              onBack={() => setScreen("start")}
              onReady={(h, s) => {
                setHost(h);
                onJoined(s);
                setScreen("host");
              }}
            />
          )}
          {screen === "join" && <JoinScreen onBack={() => setScreen("start")} onJoined={onJoined} />}
          {screen === "lobby" && session && (
            <Lobby
              me={session.user}
              onEnterRoom={enterRoom}
              onInviteSent={(_, name) => toast(`Invited ${name}. They have 30 seconds to accept.`, "success")}
            />
          )}
          {screen === "room" && session && room && <RoomView me={session.user} room={room} onRoomChange={setRoom} onLeft={leftRoom} />}
          {screen === "host" && host && <HostPanel onStop={() => void disconnect()} />}
        </main>
      </div>

      <div className="drop-overlay" aria-hidden>
        <div>Drop to share in {room?.name ?? "your room"}</div>
      </div>

      {invites[0] && (
        <InvitePrompt
          key={invites[0].id}
          invite={invites[0]}
          onAccept={enterRoom}
          onDone={() => setInvites((q) => q.slice(1))}
        />
      )}
      {!invites[0] && requests[0] && (
        <JoinRequestPrompt key={requests[0].requesterId + requests[0].roomId} req={requests[0]} onDone={() => setRequests((q) => q.slice(1))} />
      )}
      {showHelp && <ShortcutHelp rows={SHORTCUTS} onClose={() => setShowHelp(false)} />}
      {showSettings && <Settings copyMode={copyMode} onCopyMode={setCopyMode} onClose={() => setShowSettings(false)} />}
    </div>
    {overlay.mode !== "none" && <Overlay state={overlay} />}
    </>
  );
}
