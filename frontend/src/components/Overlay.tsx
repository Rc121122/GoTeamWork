// The clipboard gopher's overlay. The Go side shrinks the window and floats
// it next to the pointer (see internal/overlay); this file only draws what
// happens inside: grabbing a copy, refusing a private one, offering to
// share, and the paste picker. Every view ends by calling closeOverlay,
// which puts the window back and returns focus to the app you were in.

import { useCallback, useEffect, useRef, useState } from "react";
import { backend, errorText } from "../api/backend";
import { useAppEvent } from "../api/events";
import type { OverlayState, RecentItem, TransferState } from "../api/types";
import { isMac } from "../hooks/shortcuts";
import Gopher from "./Gopher";
import { Spinner } from "./Loaders";

const close = () => void backend.closeOverlay();

/** Runs fn after ms unless paused (while the pointer is over the gopher). */
function useAutoClose(ms: number, paused: boolean, fn = close) {
  const left = useRef(ms);
  useEffect(() => {
    if (paused) return;
    const started = Date.now();
    const t = window.setTimeout(fn, left.current);
    return () => {
      window.clearTimeout(t);
      left.current = Math.max(600, left.current - (Date.now() - started));
    };
  }, [paused, fn]);
}

export default function Overlay({ state }: { state: OverlayState }) {
  // Remount each view when a new copy arrives, so its animation replays.
  const key = `${state.mode}:${state.entryId ?? ""}:${state.preview ?? ""}`;
  return (
    <div className={`ov ov-${state.mode}`} key={key}>
      {state.mode === "shared" && <Grabbed state={state} />}
      {state.mode === "private" && <KeptPrivate />}
      {state.mode === "offer" && <Offer state={state} />}
      {state.mode === "picker" && <Picker state={state} />}
    </div>
  );
}

/** The item the gopher holds: a picture, or a card with an icon and text. */
function ItemCard({ kind, preview, image, className = "" }: { kind?: string; preview?: string; image?: string; className?: string }) {
  if (image) return <img className={`ov-card ov-card-image ${className}`} src={image} alt="" draggable={false} />;
  return (
    <div className={`ov-card ${className}`}>
      <span className={`ov-kind ov-kind-${kind === "file" || kind === "files" ? "files" : kind === "image" ? "image" : "text"}`} aria-hidden />
      <span className="ov-card-text">{preview || "Clipboard"}</span>
    </div>
  );
}

// --- copy: shared -----------------------------------------------------------

function Grabbed({ state }: { state: OverlayState }) {
  const [hover, setHover] = useState(false);
  const [undone, setUndone] = useState<"no" | "busy" | "yes">("no");
  useAutoClose(undone === "yes" ? 1400 : 3400, hover && undone === "no");

  const undo = async () => {
    if (!state.entryId) return;
    setUndone("busy");
    try {
      await backend.retractEntry(state.entryId);
      setUndone("yes");
    } catch {
      setUndone("no");
    }
  };

  return (
    <div className="ov-scene" onMouseEnter={() => setHover(true)} onMouseLeave={() => setHover(false)}>
      <div className={`ov-bubble ${undone === "yes" ? "ov-bubble-muted" : ""}`} role="status">
        {undone === "yes" ? (
          <>Taken back. Nobody can paste it now.</>
        ) : (
          <>
            <span className="ov-check" aria-hidden>✓</span> Shared with <b>{state.room || "your room"}</b>
          </>
        )}
      </div>
      <div className={`ov-actor ${undone === "yes" ? "ov-returns" : "ov-grabs"}`}>
        <Gopher mood={undone === "yes" ? "shy" : "happy"} size={118} />
        <ItemCard kind={state.kind} preview={state.preview} image={state.image} className="ov-held" />
      </div>
      {undone !== "yes" && state.entryId && (
        <button className="ov-undo" onClick={() => void undo()} disabled={undone === "busy"}>
          {undone === "busy" ? <Spinner size={11} /> : "Undo"}
        </button>
      )}
    </div>
  );
}

// --- copy: private ----------------------------------------------------------

function KeptPrivate() {
  useAutoClose(2300, false);
  return (
    <div className="ov-scene">
      <div className="ov-bubble ov-bubble-muted" role="status">
        Kept private
        <span className="ov-sub">It was marked as a password, so I didn't share it.</span>
      </div>
      <div className="ov-actor ov-peeks">
        <Gopher mood="shy" size={108} />
      </div>
    </div>
  );
}

// --- copy: ask first --------------------------------------------------------

function Offer({ state }: { state: OverlayState }) {
  const [hover, setHover] = useState(false);
  const [phase, setPhase] = useState<"ask" | "sending" | "sent" | "failed">("ask");
  const [error, setError] = useState("");
  useAutoClose(phase === "ask" ? 8000 : 1500, hover && phase === "ask");

  const share = async () => {
    setPhase("sending");
    try {
      await backend.shareClipboard();
      setPhase("sent");
    } catch (err) {
      setError(errorText(err));
      setPhase("failed");
    }
  };

  return (
    <div className="ov-scene" onMouseEnter={() => setHover(true)} onMouseLeave={() => setHover(false)}>
      <div className="ov-bubble" role="status">
        {phase === "sent" ? (
          <>
            <span className="ov-check" aria-hidden>✓</span> Shared with <b>{state.room || "your room"}</b>
          </>
        ) : phase === "failed" ? (
          <span className="ov-error">{error}</span>
        ) : (
          <>Share this with <b>{state.room || "your room"}</b>?</>
        )}
      </div>
      <div className={`ov-actor ${phase === "sent" ? "ov-runs" : "ov-offers"}`}>
        <Gopher mood={phase === "sent" ? "happy" : "carry"} size={110} />
        <ItemCard kind={state.kind} preview={state.preview} image={state.image} className="ov-held" />
      </div>
      {phase === "ask" || phase === "sending" ? (
        <div className="ov-actions">
          <button className="primary small" onClick={() => void share()} disabled={phase === "sending"}>
            {phase === "sending" ? <Spinner size={11} /> : "Share"}
          </button>
          <button className="ghost small" onClick={close}>Not now</button>
        </div>
      ) : null}
    </div>
  );
}

// --- paste picker -------------------------------------------------------------

function ago(unix: number): string {
  const s = Math.max(0, Math.round(Date.now() / 1000 - unix));
  if (s < 45) return "just now";
  if (s < 3600) return `${Math.round(s / 60)}m ago`;
  if (s < 86400) return `${Math.round(s / 3600)}h ago`;
  return `${Math.round(s / 86400)}d ago`;
}

function size(bytes?: number): string {
  if (!bytes) return "";
  const units = ["B", "KB", "MB", "GB"];
  let v = bytes;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v < 10 && i > 0 ? v.toFixed(1) : Math.round(v)} ${units[i]}`;
}

const pasteKey = isMac ? "⌘V" : "Ctrl+V";

function Picker({ state }: { state: OverlayState }) {
  const items = state.items ?? [];
  const [sel, setSel] = useState(0);
  const [phase, setPhase] = useState<"pick" | "fetching" | "ready" | "failed">("pick");
  const [progress, setProgress] = useState(0);
  const [message, setMessage] = useState("");
  const picked = useRef<RecentItem | null>(null);

  useAppEvent("gtw:transfer", (t: TransferState) => {
    if (picked.current && t.entryId === picked.current.entryId && t.direction === "download" && t.total > 0) {
      setProgress(t.done / t.total);
    }
  });

  const pick = useCallback(async (i: number) => {
    const it = items[i];
    if (!it || phase === "fetching" || phase === "ready") return;
    picked.current = it;
    setSel(i);
    setProgress(0);
    setPhase(it.kind === "files" ? "fetching" : "ready");
    try {
      const res = await backend.pasteItem(it.entryId);
      setMessage(res.note ?? "");
      setPhase("ready");
      window.setTimeout(close, res.note ? 2600 : 1100);
    } catch (err) {
      setMessage(errorText(err));
      setPhase("failed");
    }
  }, [items, phase]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        close();
      } else if (phase === "fetching" || phase === "ready") {
        return;
      } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        const n = Math.max(1, items.length);
        setSel((s) => (s + (e.key === "ArrowDown" ? 1 : n - 1)) % n);
      } else if (e.key === "Enter") {
        e.preventDefault();
        void pick(sel);
      } else if (/^[1-5]$/.test(e.key)) {
        void pick(Number(e.key) - 1);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [items.length, sel, phase, pick]);

  // Eyes follow the selected row.
  const look = items.length > 1 ? 0.6 : 0.3;
  const lookY = items.length > 0 ? -0.4 + (sel / Math.max(1, items.length - 1)) * 1.4 : 0;
  const mood = phase === "ready" ? "throw" : phase === "fetching" ? "carry" : items.length === 0 ? (state.reason === "empty" ? "wave" : "sleepy") : "idle";

  return (
    <div className="ov-picker" onMouseDown={(e) => e.target === e.currentTarget && close()}>
      <div className="ov-panel" role="dialog" aria-label="Team clipboard">
        <div className="ov-peek">
          <Gopher mood={mood} size={92} look={look} lookY={lookY} />
        </div>
        <header className="ov-head">
          <div>
            <h2>Team clipboard</h2>
            <span className="muted small">
              {phase === "ready"
                ? message || `On your clipboard. Press ${pasteKey} to paste.`
                : phase === "fetching"
                  ? "Fetching the files…"
                  : items.length
                    ? "Pick one to paste"
                    : ""}
            </span>
          </div>
        </header>

        {items.length === 0 ? (
          <Empty reason={state.reason} shortcut={state.shortcut} />
        ) : (
          <ol className="ov-list">
            {items.map((it, i) => (
              <li key={it.entryId}>
                <button
                  className={`ov-row ${i === sel ? "selected" : ""} ${picked.current?.entryId === it.entryId && phase !== "pick" ? `is-${phase}` : ""}`}
                  onMouseEnter={() => phase === "pick" && setSel(i)}
                  onClick={() => void pick(i)}
                  disabled={phase === "fetching"}
                >
                  <span className="ov-num" aria-hidden>{i + 1}</span>
                  {it.image ? (
                    <img className="ov-thumb" src={it.image} alt="" draggable={false} />
                  ) : (
                    <span className={`ov-kind ov-kind-${it.kind}`} aria-hidden />
                  )}
                  <span className="ov-row-main">
                    <span className="ov-row-title">{it.preview}</span>
                    <span className="ov-row-meta">
                      {it.mine ? "You" : it.userName} · {ago(it.time)}
                      {it.size ? ` · ${size(it.size)}` : ""}
                    </span>
                    {picked.current?.entryId === it.entryId && phase === "fetching" && (
                      <span className="progress-track ov-row-progress">
                        <span className="progress-fill" style={{ width: `${Math.max(4, progress * 100)}%` }} />
                      </span>
                    )}
                  </span>
                  {picked.current?.entryId === it.entryId && phase === "fetching" && <Spinner size={14} />}
                  {picked.current?.entryId === it.entryId && phase === "ready" && <span className="ov-check" aria-hidden>✓</span>}
                </button>
              </li>
            ))}
          </ol>
        )}

        {phase === "failed" && <p className="ov-error small">{message}</p>}
        <footer className="ov-foot">
          {items.length > 0 && (
            <>
              <span><kbd>↑</kbd><kbd>↓</kbd> choose</span>
              <span><kbd>↵</kbd> paste</span>
            </>
          )}
          <span><kbd>esc</kbd> close</span>
        </footer>
      </div>
    </div>
  );
}

function Empty({ reason, shortcut }: { reason?: OverlayState["reason"]; shortcut: string }) {
  const open = () => void backend.openMainWindow();
  switch (reason) {
    case "no-session":
      return (
        <div className="ov-empty">
          <p>You're not connected to a team yet.</p>
          <button className="primary small" onClick={open}>Open GoTeamWork</button>
        </div>
      );
    case "no-room":
      return (
        <div className="ov-empty">
          <p>Join a room to see what your team shares.</p>
          <button className="primary small" onClick={open}>Open GoTeamWork</button>
        </div>
      );
    case "error":
      return (
        <div className="ov-empty">
          <p>I couldn't reach the host just now.</p>
          <button className="secondary small" onClick={open}>Open GoTeamWork</button>
        </div>
      );
    default:
      return (
        <div className="ov-empty">
          <p>Nothing shared yet.</p>
          <p className="muted small">Copy something anywhere and I'll bring it to your team. {shortcut} opens this list.</p>
        </div>
      );
  }
}
