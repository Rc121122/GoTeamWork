import { useCallback, useEffect, useState } from "react";
import { ClipboardSetText } from "../../wailsjs/runtime/runtime";
import { backend, errorText } from "../api/backend";
import { useAppEvent } from "../api/events";
import type { HostOverview } from "../api/types";
import { useToast } from "./Toasts";

/** What the host sees: the join code to share, and who is connected. */
export default function HostPanel({ onStop }: { onStop: () => void }) {
  const toast = useToast();
  const [ov, setOv] = useState<HostOverview | null>(null);
  const [busy, setBusy] = useState(false);

  const refresh = useCallback(() => {
    backend.hostOverview().then(setOv).catch((err) => toast(errorText(err), "error"));
  }, [toast]);
  useEffect(refresh, [refresh]);
  useAppEvent("gtw:host", refresh);

  if (!ov) return <div className="panel host-panel"><p className="muted">Loading…</p></div>;
  const { info } = ov;

  const copy = (text: string, what: string) => {
    void ClipboardSetText(text).then(() => toast(`${what} copied`, "success"));
  };

  return (
    <div className="host-panel">
      <section className="panel">
        <h2>People join with this code</h2>
        <button className="join-code" onClick={() => copy(info.joinCode, "Join code")} title="Click to copy">
          {info.joinCode}
        </button>
        <p className="muted small">
          Read it out or send it privately. It lets people in and proves to their app that it reached this computer.
          Security key <code>{info.fingerprint}</code>.
        </p>
        <div className="form-actions left">
          <button className="secondary" onClick={() => copy(info.joinCode, "Join code")}>Copy code</button>
          <button
            className="ghost"
            onClick={() =>
              backend.newJoinCode().then(() => {
                refresh();
                toast("New code made. People already here stay connected.", "success");
              }).catch((err) => toast(errorText(err), "error"))
            }
          >
            Make a new code
          </button>
        </div>
      </section>

      {info.internetAvailable && <section className="panel">
        <div className="switch-row">
          <div>
            <h3>Share over the internet</h3>
            <p className="muted small">
              For people who are not on this network. They paste the invite instead of the code. Traffic goes through
              an encrypted tunnel (tailcat, from Tailscale), and their app still checks this computer's security key.
            </p>
          </div>
          <input
            type="checkbox"
            aria-label="Share over the internet"
            checked={info.internet}
            disabled={busy}
            onChange={(e) => {
              const on = e.target.checked;
              setBusy(true);
              backend
                .setInternetSharing(on)
                .then(() => {
                  localStorage.setItem("gtw.internet", on ? "on" : "off");
                  refresh();
                })
                .catch((err) => toast(errorText(err), "error"))
                .finally(() => setBusy(false));
            }}
          />
        </div>
        {busy && !info.internet && <p className="muted small">Reaching the relay…</p>}
        {info.internet && info.internetInvite && (
          <>
            <button className="join-code invite" onClick={() => copy(info.internetInvite!, "Internet invite")} title="Click to copy">
              {info.internetInvite}
            </button>
            <p className="muted small">Send it privately: anyone with the invite can join. It stays the same when you restart.</p>
            <div className="form-actions left">
              <button className="secondary" onClick={() => copy(info.internetInvite!, "Internet invite")}>Copy invite</button>
              <button
                className="ghost"
                disabled={busy}
                onClick={() => {
                  setBusy(true);
                  backend
                    .newInternetInvite()
                    .then(() => {
                      refresh();
                      toast("New invite made. People joined over the internet need the new one.", "success");
                    })
                    .catch((err) => toast(errorText(err), "error"))
                    .finally(() => setBusy(false));
                }}
              >
                Make a new invite
              </button>
            </div>
          </>
        )}
      </section>}

      <section className="panel">
        <h3>Address</h3>
        <p className="muted small">
          {info.discoverable ? "Others on this network see this host automatically. If not, they can type an address:" : "Automatic discovery is off on this network; others can type an address:"}
        </p>
        <ul className="addr-list">
          {info.addresses.map((a) => (
            <li key={a}>
              <code>{a}</code>
              <button className="link" onClick={() => copy(a, "Address")}>Copy</button>
            </li>
          ))}
          {info.addresses.length === 0 && <li className="muted small">No network address found. Are you connected?</li>}
        </ul>
      </section>

      <section className="panel">
        <h3>Connected · {ov.users.filter((u) => u.isOnline).length}</h3>
        <div className="list compact">
          {ov.users.map((u) => (
            <div className="row" key={u.id}>
              <span className="row-title">
                <span className={`presence ${u.isOnline ? "on" : ""}`} />
                {u.name}
              </span>
              <span className="muted small">{u.roomId ? ov.rooms.find((r) => r.id === u.roomId)?.name ?? "In a room" : "Lobby"}</span>
            </div>
          ))}
        </div>
        <div className="form-actions left">
          <button className="danger" onClick={onStop}>Stop hosting</button>
        </div>
      </section>
    </div>
  );
}
