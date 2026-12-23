import { useShortcuts } from "../hooks/shortcuts";
import Gopher from "./Gopher";

interface Props {
  onHost: () => void;
  onJoin: () => void;
}

/** First screen: host on this computer or join someone else. */
export default function StartScreen({ onHost, onJoin }: Props) {
  useShortcuts([
    { combo: "h", label: "Host", run: onHost },
    { combo: "j", label: "Join", run: onJoin },
  ]);
  return (
    <div className="center-screen">
      <div className="hero-gopher">
        <Gopher mood="wave" size={120} />
      </div>
      <h1>GoTeamWork</h1>
      <p className="muted">Copy on one computer, paste on your teammate's. Files, pictures and text, always sent encrypted.</p>
      <div className="choice-grid">
        <button className="choice" onClick={onJoin} autoFocus>
          <span className="choice-title">Join a host</span>
          <span className="choice-sub">Someone nearby is already hosting</span>
          <kbd>J</kbd>
        </button>
        <button className="choice" onClick={onHost}>
          <span className="choice-title">Host on this computer</span>
          <span className="choice-sub">Others join you with a code</span>
          <kbd>H</kbd>
        </button>
      </div>
    </div>
  );
}
