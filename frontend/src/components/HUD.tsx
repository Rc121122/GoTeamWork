import { useEffect, useState } from "react";
import carry from "../assets/gopher/gopher_carry.webp";
import fileImg from "../assets/gopher/gopher_folder.webp";
import imageImg from "../assets/gopher/gopher_image.webp";
import textImg from "../assets/gopher/gopher_text.webp";
import { backend, errorText } from "../api/backend";
import type { ClipboardHint } from "../api/types";
import { formatCombo, useShortcuts } from "../hooks/shortcuts";
import { Dots } from "./Loaders";

const art = { text: textImg, image: imageImg, file: fileImg };

/**
 * The small window that pops up next to the pointer after a copy.
 * Click the gopher or press Enter to share; Esc or waiting dismisses it.
 */
export default function HUD({ hint, onClose }: { hint: ClipboardHint; onClose: () => void }) {
  const [state, setState] = useState<"idle" | "sending" | "sent" | "error">("idle");
  const [message, setMessage] = useState("");

  useEffect(() => {
    if (state !== "idle") return;
    const t = window.setTimeout(onClose, 5000);
    return () => window.clearTimeout(t);
  }, [state, onClose, hint]);

  const share = async () => {
    if (state !== "idle") return;
    setState("sending");
    try {
      await backend.shareClipboard();
      setState("sent");
      window.setTimeout(onClose, 900);
    } catch (err) {
      setMessage(errorText(err));
      setState("error");
      window.setTimeout(onClose, 2500);
    }
  };

  useShortcuts([
    { combo: "enter", label: "Share", run: () => void share() },
    { combo: "escape", label: "Dismiss", run: onClose },
  ]);

  return (
    <div className="hud" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <button className={`hud-gopher ${state}`} onClick={() => void share()} aria-label="Share what you copied" autoFocus>
        <img src={state === "idle" ? art[hint.kind] ?? textImg : carry} alt="" draggable={false} />
      </button>
      <div className="hud-caption">
        {state === "idle" && (
          <>
            <span className="hud-preview">{hint.preview || "Clipboard"}</span>
            <span className="muted small">Click or {formatCombo("enter")} to share · {formatCombo("escape")} to dismiss</span>
          </>
        )}
        {state === "sending" && <span className="ld-busy">Sharing <Dots size={4} /></span>}
        {state === "sent" && <span className="ok-text">Shared</span>}
        {state === "error" && <span className="error-text">{message}</span>}
      </div>
    </div>
  );
}
