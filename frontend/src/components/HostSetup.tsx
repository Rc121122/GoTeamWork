import { useState, type FormEvent } from "react";
import { backend, errorText } from "../api/backend";
import type { HostInfo, SessionInfo } from "../api/types";
import { useShortcuts } from "../hooks/shortcuts";
import { BusyLabel } from "./Loaders";

interface Props {
  onReady: (host: HostInfo, session: SessionInfo) => void;
  onBack: () => void;
}

/** Starts hosting and joins the hosted server as the local user. */
export default function HostSetup({ onReady, onBack }: Props) {
  const [hostName, setHostName] = useState("");
  const [userName, setUserName] = useState(localStorage.getItem("gtw.name") ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useShortcuts([{ combo: "escape", label: "Back", run: onBack }], !busy);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!userName.trim()) {
      setError("Enter your name");
      return;
    }
    setBusy(true);
    setError("");
    try {
      let host = await backend.startHost(hostName);
      const session = await backend.joinOwnHost(userName);
      // Turn internet sharing back on if it was on last time. A failure here
      // (offline, relay unreachable) is not fatal: the LAN still works.
      if (localStorage.getItem("gtw.internet") === "on") {
        host = await backend.setInternetSharing(true).catch(() => host);
      }
      localStorage.setItem("gtw.name", userName.trim());
      onReady(host, session);
    } catch (err) {
      setError(errorText(err));
      setBusy(false);
    }
  };

  return (
    <div className="center-screen">
      <form className="card form-card" onSubmit={submit}>
        <h2>Host on this computer</h2>
        <p className="muted">People on your network will see this host and join with a code you show them.</p>
        <label>
          Host name <span className="muted">(optional)</span>
          <input value={hostName} onChange={(e) => setHostName(e.target.value)} placeholder="This computer's name" disabled={busy} />
        </label>
        <label>
          Your name
          <input value={userName} onChange={(e) => setUserName(e.target.value)} placeholder="How others see you" disabled={busy} autoFocus maxLength={32} />
        </label>
        {error && <p className="form-error">{error}</p>}
        <div className="form-actions">
          <button type="button" className="ghost" onClick={onBack} disabled={busy}>Back</button>
          <button type="submit" className="primary" disabled={busy}><BusyLabel busy={busy} busyText="Starting">Start hosting</BusyLabel></button>
        </div>
      </form>
    </div>
  );
}
