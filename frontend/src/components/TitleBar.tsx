import { WindowHide, WindowMinimise, WindowToggleMaximise } from "../../wailsjs/runtime/runtime";
import { isMac } from "../hooks/shortcuts";
import { Dots } from "./Loaders";

interface Props {
  title: string;
  status?: { label: string; tone: "ok" | "warn" | "off" };
}

/**
 * The window's title bar. The whole bar drags the window.
 * Windows and Linux windows are frameless, so the bar draws its own buttons.
 * On macOS the system draws the close, minimise and zoom buttons over the
 * left of the bar, so the bar leaves room for them instead.
 */
export default function TitleBar({ title, status }: Props) {
  return (
    <header className={isMac ? "titlebar titlebar-mac" : "titlebar"} style={{ ["--wails-draggable" as string]: "drag" }} onDoubleClick={WindowToggleMaximise}>
      <div className={isMac ? "titlebar-spacer-mac" : "titlebar-spacer"} />
      <div className="titlebar-title">
        <span className="brand-dot" aria-hidden />
        {title}
        {status && (
          <span className={`status-pill status-${status.tone}`}>
            {status.tone === "warn" && <Dots size={3} />}
            {status.label}
          </span>
        )}
      </div>
      {!isMac && (
        <div className="window-buttons" style={{ ["--wails-draggable" as string]: "no-drag" }}>
          <button aria-label="Minimise" onClick={WindowMinimise}>—</button>
          <button aria-label="Maximise" onClick={WindowToggleMaximise}>▢</button>
          <button aria-label="Close" title="Close the window. GoTeamWork keeps running so the gopher still works; quit it from Settings." className="close" onClick={WindowHide}>✕</button>
        </div>
      )}
    </header>
  );
}
