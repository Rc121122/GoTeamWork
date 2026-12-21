import { useCallback, useEffect, useState } from "react";
import { ClipboardSetText } from "../../wailsjs/runtime/runtime";
import { backend, errorText } from "../api/backend";
import { useAppEvent } from "../api/events";
import type { HostOverview } from "../api/types";
import { useToast } from "./Toasts";
import { Orbit, Skeleton } from "./Loaders";

/** What the host sees: the join code to share, and who is connected. */
export default function HostPanel({ onStop }: { onStop: () => void }) {
  const toast = useToast();
  const [ov, setOv] = useState<HostOverview | null>(null);
  const [busy, setBusy] = useState(false);
  // "Not now" hides the question until the host asks for it again.
  const [later, setLater] = useState(localStorage.getItem("gtw.internet") === "off");

  const refresh = useCallback(() => {
    backend.hostOverview().then(setOv).catch((err) => toast(errorText(err), "error"));
  }, [toast]);
  useEffect(refresh, [refresh]);
  useAppEvent("gtw:host", refresh);

  if (!ov)
    return (
      <div className="panel host-panel" role="status" aria-label="Loading host details">
        <Skeleton width={180} height={18} />
        <Skeleton width={320} height={40} />
        <Skeleton width="60%" height={12} />
      </div>
    );
  const { info } = ov;

  const setInternet = (on: boolean) => {
    setBusy(true);
    backend
      .setInternetSharing(on)
      .then(() => {
        localStorage.setItem("gtw.internet", on ? "on" : "off");
        if (!on) setLater(true);
        refresh();
      })
      .catch((err) => toast(errorText(err), "error"))
      .finally(() => setBusy(false));
  };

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

      {info.internetAvailable && (
        <section className="panel">
          {!info.internet && !later && (
            <div className="ask" role="group" aria-labelledby="ask-tailcat">
              <h2 id="ask-tailcat">Enable tailcat?</h2>
              <p className="muted">Tailcat allows devices on different networks to connect securely.</p>
              {busy && (
                <p className="muted small ld-busy">
                  <Orbit size={18} />
                  Reaching the tailcat relay…
                </p>
              )}
              <div className="form-actions left">
                <button className="primary" disabled={busy} onClick={() => setInternet(true)} autoFocus>
                  Yes
                </button>
                <button className="ghost" disabled={busy} onClick={() => setLater(true)}>
                  Not now
                </button>
              </div>
            </div>
          )}
          {!info.internet && later && (
            <div className="switch-row">
              <span className="muted small">Tailcat is off. Only people on this network can join.</span>
              <button className="link" onClick={() => setLater(false)}>Enable tailcat</button>
            </div>
          )}
          {info.internet && info.internetInvite && (
            <>
              <h3>Tailcat is on</h3>
              <p className="muted small">
                People on other networks paste this invite instead of the code. Send it privately: anyone with it can join.
                It stays the same when you restart.
              </p>
              <button className="join-code invite" onClick={() => copy(info.internetInvite!, "Invite")} title="Click to copy">
                {info.internetInvite}
              </button>
              <div className="form-actions left">
                <button className="secondary" onClick={() => copy(info.internetInvite!, "Invite")}>Copy invite</button>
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
                <button className="ghost" disabled={busy} onClick={() => setInternet(false)}>
                  Turn off
                </button>
              </div>
            </>
          )}
        </section>
      )}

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
