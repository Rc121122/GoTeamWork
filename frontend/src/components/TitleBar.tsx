import { Quit, WindowMinimise, WindowToggleMaximise } from "../../wailsjs/runtime/runtime";
import { isMac } from "../hooks/shortcuts";

interface Props {
  title: string;
  status?: { label: string; tone: "ok" | "warn" | "off" };
}

/** Frameless window title bar. The whole bar drags the window. */
export default function TitleBar({ title, status }: Props) {
  return (
    <header className="titlebar" style={{ ["--wails-draggable" as string]: "drag" }} onDoubleClick={WindowToggleMaximise}>
      {/* macOS draws its own traffic lights on the left. */}
      <div className={isMac ? "titlebar-spacer-mac" : "titlebar-spacer"} />
      <div className="titlebar-title">
        <span className="brand-dot" aria-hidden />
        {title}
        {status && <span className={`status-pill status-${status.tone}`}>{status.label}</span>}
      </div>
      {!isMac && (
        <div className="window-buttons" style={{ ["--wails-draggable" as string]: "no-drag" }}>
          <button aria-label="Minimise" onClick={WindowMinimise}>—</button>
          <button aria-label="Maximise" onClick={WindowToggleMaximise}>▢</button>
          <button aria-label="Close" className="close" onClick={Quit}>✕</button>
        </div>
      )}
    </header>
  );
}
