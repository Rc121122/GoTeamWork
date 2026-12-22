import { useEffect, useState, type ReactNode } from "react";
import { Quit } from "../../wailsjs/runtime/runtime";
import { backend, errorText } from "../api/backend";
import type { CopyMode, Invite, JoinRequestPayload, Room, ShortcutInfo, User } from "../api/types";
import { formatCombo, useShortcuts } from "../hooks/shortcuts";
import { useToast } from "./Toasts";
import { SkeletonRows } from "./Loaders";

function Modal({ title, children, onClose }: { title: string; children: ReactNode; onClose?: () => void }) {
  return (
    <div className="modal-backdrop" onMouseDown={(e) => e.target === e.currentTarget && onClose?.()}>
      <div className="modal" role="dialog" aria-modal aria-label={title}>
        <div className="modal-head">
          <h3>{title}</h3>
          {onClose && <button className="icon" aria-label="Close" onClick={onClose}>✕</button>}
        </div>
        {children}
      </div>
    </div>
  );
}

function useCountdown(expiresAt: number) {
  const [left, setLeft] = useState(() => Math.max(0, Math.ceil(expiresAt - Date.now() / 1000)));
  useEffect(() => {
    const t = window.setInterval(() => setLeft(Math.max(0, Math.ceil(expiresAt - Date.now() / 1000))), 250);
    return () => window.clearInterval(t);
  }, [expiresAt]);
  return left;
}

/** An invitation someone sent you. Enter accepts, Esc declines. */
export function InvitePrompt({ invite, onAccept, onDone }: { invite: Invite; onAccept: (room: Room) => void; onDone: () => void }) {
  const toast = useToast();
  const left = useCountdown(invite.expiresAt);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (left === 0) onDone();
  }, [left, onDone]);

  const accept = async () => {
    setBusy(true);
    try {
      onAccept(await backend.acceptInvite(invite.id));
    } catch (err) {
      toast(errorText(err), "error");
    }
    onDone();
  };
  const decline = () => {
    void backend.declineInvite(invite.id).catch(() => {});
    onDone();
  };
  useShortcuts([
    { combo: "enter", label: "Accept", run: () => void accept(), inInputs: true },
    { combo: "escape", label: "Decline", run: decline },
  ], !busy);

  return (
    <Modal title="Invitation">
      <p>
        <strong>{invite.inviter}</strong> invites you{invite.roomName ? <> to <strong>{invite.roomName}</strong></> : " to a new room"}.
      </p>
      <blockquote className="quote">{invite.message}</blockquote>
      <p className="muted small">Expires in {left}s</p>
      <div className="form-actions">
        <button className="ghost" onClick={decline} disabled={busy}>Decline <kbd>{formatCombo("escape")}</kbd></button>
        <button className="primary" onClick={() => void accept()} disabled={busy} autoFocus>Accept <kbd>{formatCombo("enter")}</kbd></button>
      </div>
    </Modal>
  );
}

/** Someone asked to join your room. Enter lets them in, Esc says no. */
export function JoinRequestPrompt({ req, onDone }: { req: JoinRequestPayload; onDone: () => void }) {
  const toast = useToast();
  const approve = async () => {
    try {
      await backend.approveJoin(req.roomId, req.requesterId);
    } catch (err) {
      toast(errorText(err), "error");
    }
    onDone();
  };
  const reject = () => {
    void backend.rejectJoin(req.roomId, req.requesterId).catch(() => {});
    onDone();
  };
  useShortcuts([
    { combo: "enter", label: "Approve", run: () => void approve(), inInputs: true },
    { combo: "escape", label: "Reject", run: reject },
  ]);
  return (
    <Modal title="Join request">
      <p>
        <strong>{req.requesterName}</strong> wants to join <strong>{req.roomName}</strong>.
      </p>
      <div className="form-actions">
        <button className="ghost" onClick={reject}>Not now <kbd>{formatCombo("escape")}</kbd></button>
        <button className="primary" onClick={() => void approve()} autoFocus>Let in <kbd>{formatCombo("enter")}</kbd></button>
      </div>
    </Modal>
  );
}

/** Pick people to invite into the current room. */
export function InvitePicker({ me, room, onClose }: { me: User; room: Room; onClose: () => void }) {
  const toast = useToast();
  const [users, setUsers] = useState<User[] | null>(null);
  const [sent, setSent] = useState<Set<string>>(new Set());
  useShortcuts([{ combo: "escape", label: "Close", run: onClose }]);

  useEffect(() => {
    backend.users().then(setUsers).catch((err) => toast(errorText(err), "error"));
  }, [toast]);

  const candidates = (users ?? []).filter((u) => u.id !== me.id && !room.userIds.includes(u.id));
  const invite = async (u: User) => {
    try {
      await backend.invite(u.id, `Join ${room.name}`);
      setSent((s) => new Set(s).add(u.id));
    } catch (err) {
      toast(errorText(err), "error");
    }
  };

  return (
    <Modal title={`Invite to ${room.name}`} onClose={onClose}>
      {users === null && <SkeletonRows rows={3} label="Loading people" />}
      {users !== null && candidates.length === 0 && <p className="muted">Everyone is already here.</p>}
      <div className="list">
        {candidates.map((u) => (
          <div key={u.id} className="row">
            <div className="row-main">
              <span className="row-title">
                <span className={`presence ${u.isOnline ? "on" : ""}`} />
                {u.name}
              </span>
              <span className="muted small">{u.roomId ? "In another room" : u.isOnline ? "Available" : "Offline"}</span>
            </div>
            <button className="secondary" disabled={sent.has(u.id) || !!u.roomId || !u.isOnline} onClick={() => void invite(u)}>
              {sent.has(u.id) ? "Invited" : "Invite"}
            </button>
          </div>
        ))}
      </div>
    </Modal>
  );
}

export interface ShortcutRow {
  combo: string;
  label: string;
}

/** Lists keyboard shortcuts. Opened with "?". */
export function ShortcutHelp({ rows, onClose }: { rows: ShortcutRow[]; onClose: () => void }) {
  useShortcuts([{ combo: "escape", label: "Close", run: onClose }, { combo: "?", label: "Close", run: onClose }]);
  return (
    <Modal title="Keyboard shortcuts" onClose={onClose}>
      <table className="shortcut-table">
        <tbody>
          {rows.map((r) => (
            <tr key={r.combo + r.label}>
              <td><kbd>{formatCombo(r.combo)}</kbd></td>
              <td>{r.label}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </Modal>
  );
}

/** App settings. */
export function Settings({ copyMode, onCopyMode, onClose }: { copyMode: CopyMode; onCopyMode: (m: CopyMode) => void; onClose: () => void }) {
  const toast = useToast();
  const [folder, setFolder] = useState("");
  const [shortcut, setShortcut] = useState<ShortcutInfo | null>(null);
  useShortcuts([{ combo: "escape", label: "Close", run: onClose }]);
  useEffect(() => {
    backend.downloadsFolder().then(setFolder).catch(() => {});
    backend.shortcutInfo().then(setShortcut).catch(() => {});
  }, []);
  const modes: { id: CopyMode; title: string; hint: string }[] = [
    { id: "auto", title: "Share automatically", hint: "The gopher grabs it and shares it with your room. You can undo for a few seconds." },
    { id: "ask", title: "Ask me first", hint: "The gopher offers to share; nothing goes without a click." },
    { id: "off", title: "Off", hint: "Copying does nothing. Share from the room instead." },
  ];
  return (
    <Modal title="Settings" onClose={onClose}>
      <fieldset className="setting radio-group">
        <legend className="label">When I copy something in another app</legend>
        {modes.map((m) => (
          <label key={m.id} className={`radio-row ${copyMode === m.id ? "on" : ""}`}>
            <input type="radio" name="copy-mode" checked={copyMode === m.id} onChange={() => onCopyMode(m.id)} />
            <span>
              {m.title}
              <span className="hint">{m.hint}</span>
            </span>
          </label>
        ))}
        <span className="hint">Anything a password manager marks as private is never shared.</span>
      </fieldset>
      <div className="setting">
        <span className="label">Paste from the team</span>
        {shortcut?.available ? (
          <span className="hint">
            Press <kbd>{shortcut.label}</kbd> in any app to see the room's five newest items and pick one to paste.
          </span>
        ) : (
          <span className="hint">{shortcut?.problem ?? "Checking…"} The Team clipboard button in a room opens the same list.</span>
        )}
      </div>
      <div className="setting">
        <span className="label">Downloads are saved to</span>
        <code className="path">{folder}</code>
      </div>
      <div className="setting">
        <span className="label">Trusted hosts</span>
        <span className="hint">Hosts you joined before are remembered by their security key, so you don't need their code again.</span>
        <button
          className="ghost small"
          onClick={() => {
            void backend.forgetHosts();
            toast("Forgot all trusted hosts", "success");
          }}
        >
          Forget trusted hosts
        </button>
      </div>
      <div className="setting">
        <span className="label">Running in the background</span>
        <span className="hint">Closing the window keeps GoTeamWork running so the gopher keeps working. Open the app again to bring the window back.</span>
        <button className="ghost small danger-text" onClick={() => Quit()}>Quit GoTeamWork</button>
      </div>
    </Modal>
  );
}
