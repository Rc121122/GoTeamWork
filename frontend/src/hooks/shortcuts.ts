import { useEffect, useRef } from "react";

export const isMac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);

/**
 * A keyboard shortcut. combo is lowercase and "+"-separated, with "mod"
 * meaning ⌘ on macOS and Ctrl elsewhere: "mod+shift+v", "escape", "?".
 */
export interface Shortcut {
  combo: string;
  label: string;
  run: () => void;
  /** Also fire while typing in a text field. Combos with mod always do. */
  inInputs?: boolean;
}

function matches(e: KeyboardEvent, combo: string): boolean {
  const parts = combo.split("+");
  const key = parts[parts.length - 1];
  const mod = parts.includes("mod");
  const shift = parts.includes("shift");
  const alt = parts.includes("alt");
  const modDown = isMac ? e.metaKey : e.ctrlKey;
  if (mod !== modDown || alt !== e.altKey) return false;
  // "?" is shift+/ on most layouts; compare the produced character for it.
  if (key === "?") return e.key === "?";
  if (shift !== e.shiftKey) return false;
  return e.key.toLowerCase() === key;
}

function typing(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null;
  if (!el) return false;
  const tag = el.tagName;
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || el.isContentEditable;
}

/** Registers shortcuts while the component is mounted and enabled. */
export function useShortcuts(shortcuts: Shortcut[], enabled = true) {
  const ref = useRef(shortcuts);
  ref.current = shortcuts;
  useEffect(() => {
    if (!enabled) return;
    const onKey = (e: KeyboardEvent) => {
      for (const s of ref.current) {
        if (!matches(e, s.combo)) continue;
        const hasMod = s.combo.includes("mod") || s.combo === "escape";
        if (typing(e.target) && !hasMod && !s.inInputs) continue;
        e.preventDefault();
        s.run();
        return;
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [enabled]);
}

/** Formats a combo for display: "⌘⇧V" on macOS, "Ctrl+Shift+V" elsewhere. */
export function formatCombo(combo: string): string {
  const parts = combo.split("+").map((p) => {
    switch (p) {
      case "mod":
        return isMac ? "⌘" : "Ctrl";
      case "shift":
        return isMac ? "⇧" : "Shift";
      case "alt":
        return isMac ? "⌥" : "Alt";
      case "escape":
        return "Esc";
      case "enter":
        return isMac ? "↩" : "Enter";
      default:
        return p.length === 1 ? p.toUpperCase() : p;
    }
  });
  return isMac ? parts.join("") : parts.join("+");
}
