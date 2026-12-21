import { useCallback, useEffect, useState, type FormEvent } from "react";
import { backend, errorText } from "../api/backend";
import type { FoundHost, SessionInfo } from "../api/types";
import { useShortcuts } from "../hooks/shortcuts";
import { BusyLabel, Radar } from "./Loaders";

interface Props {
  onJoined: (session: SessionInfo) => void;
  onBack: () => void;
}

/** Finds hosts on the network and joins one with its code. */
export default function JoinScreen({ onJoined, onBack }: Props) {
  const [hosts, setHosts] = useState<FoundHost[]>([]);
  const [searching, setSearching] = useState(false);
  const [selected, setSelected] = useState<FoundHost | null>(null);
  const [address, setAddress] = useState("");
  const [code, setCode] = useState("");
  const [name, setName] = useState(localStorage.getItem("gtw.name") ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const search = useCallback(async () => {
    setSearching(true);
    try {
      const found = await backend.discoverHosts();
      setHosts(found);
      if (found.length === 1) pick(found[0]);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setSearching(false);
    }
  }, []);

  useEffect(() => {
    void search();
  }, [search]);

  useShortcuts([
    { combo: "escape", label: "Back", run: onBack },
    { combo: "mod+r", label: "Search again", run: () => void search() },
  ], !busy);

  const pick = (h: FoundHost) => {
    setSelected(h);
    setAddress(h.address);
    setError("");
  };

  const isInvite = /^tc\S+#\S+$/.test(address.trim());
  const needsCode = !isInvite && (!selected?.trusted);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!address.trim()) return setError("Pick a host or type its address");
    // A tunnel address without a code is fine for a host joined before; the
    // app remembers its code and says so if it does not.
    const tunnelOnly = /^tc\S+$/.test(address.trim());
    if (needsCode && !tunnelOnly && !code.trim()) return setError("Enter the join code shown on the host");
    if (!name.trim()) return setError("Enter your name");
    setBusy(true);
    setError("");
    try {
      const session = await backend.connect({
        address,
        joinCode: needsCode ? code : "",
        fingerprint: selected?.address === address ? selected.fingerprint ?? "" : "",
        name,
      });
      localStorage.setItem("gtw.name", name.trim());
      onJoined(session);
    } catch (err) {
      setError(errorText(err));
      setBusy(false);
    }
  };

  return (
    <div className="center-screen">
      <form className="card form-card wide" onSubmit={submit}>
        <h2>Join a host</h2>

        <div className="section-head">
          <span className="label">Hosts nearby</span>
          <button type="button" className="link" onClick={() => void search()} disabled={searching}>
            <BusyLabel busy={searching} busyText="Searching">Search again</BusyLabel>
          </button>
        </div>
        <div className="host-list" role="listbox" aria-label="Hosts nearby">
          {hosts.length === 0 && !searching && <p className="muted small">No hosts found. Type the address the host shows.</p>}
          {searching && hosts.length === 0 && (
            <div className="ld-search">
              <Radar size={44} />
              <span className="muted small">Looking for hosts on your network…</span>
            </div>
          )}
          {hosts.map((h) => (
            <button
              type="button"
              role="option"
              aria-selected={selected?.address === h.address}
              key={h.address}
              className={`host-item ${selected?.address === h.address ? "selected" : ""}`}
              onClick={() => pick(h)}
            >
              <span className="host-name">{h.name}</span>
              <span className="muted small">{h.address}</span>
              {h.trusted && <span className="badge">Trusted</span>}
            </button>
          ))}
        </div>

        <label>
          Address or internet invite
          <input
            value={address}
            onChange={(e) => {
              setAddress(e.target.value);
              setSelected(null);
            }}
            placeholder="192.168.1.20, or paste an internet invite"
            disabled={busy}
            spellCheck={false}
            autoComplete="off"
          />
          {isInvite && <span className="hint">Internet invite: the join code is included, so there is nothing else to type.</span>}
        </label>
        {needsCode && (
          <label>
            Join code
            <input
              className="code-input"
              value={code}
              onChange={(e) => setCode(e.target.value.toUpperCase())}
              placeholder="XXXX-XXXX-XXXX-XXXX"
              disabled={busy}
              spellCheck={false}
              autoComplete="off"
            />
            <span className="hint">Shown on the host's screen. It proves you reached the right computer.</span>
          </label>
        )}
        <label>
          Your name
          <input value={name} onChange={(e) => setName(e.target.value)} placeholder="How others see you" disabled={busy} maxLength={32} />
        </label>
        {error && <p className="form-error">{error}</p>}
        <div className="form-actions">
          <button type="button" className="ghost" onClick={onBack} disabled={busy}>Back</button>
          <button type="submit" className="primary" disabled={busy}><BusyLabel busy={busy} busyText="Connecting">Join</BusyLabel></button>
        </div>
      </form>
    </div>
  );
}
