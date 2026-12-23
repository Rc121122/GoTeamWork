// Loading indicators: plain CSS and SVG, no dependencies, so they add almost
// nothing to the install size. Each one shows a different kind of waiting,
// so people can tell at a glance what the app is doing:
//
//   Spinner   a short wait for one action (a button that is working)
//   Dots      waiting on someone or something else (reconnecting, sending)
//   Radar     looking for something nearby (hosts on the network)
//   Orbit     reaching something far away (the tailcat relay)
//   Skeleton  content that is on its way (lists, the timeline)
//
// The designs follow ideas from these MIT-licensed projects; the code here is
// written from scratch:
//   SpinKit (tobiasahlin/SpinKit), loaders.css (ConnorAtherton/loaders.css),
//   css-loaders (lukehaas/css-loaders), svg-spinners (n3r4zzurr0/svg-spinners),
//   SVG-Loaders (SamHerbert/SVG-Loaders), ldrs (GriffinJohnston/ldrs),
//   react-spinners (davidhu2000/react-spinners) and
//   react-loading-skeleton (dvtng/react-loading-skeleton).
//
// Every loader takes its colour from the text around it (currentColor) and is
// announced to screen readers through its label. Motion stops when the
// system asks for reduced motion (see styles.css).

import type { CSSProperties, ReactNode } from "react";

interface LoaderProps {
  /** What is happening, for screen readers. Leave empty when visible text already says it. */
  label?: string;
  /** Size in pixels. */
  size?: number;
  className?: string;
}

function a11y(label?: string) {
  return label ? { role: "status", "aria-label": label } : { "aria-hidden": true };
}

/** A ring with a moving arc. */
export function Spinner({ label, size = 14, className = "" }: LoaderProps) {
  return (
    <svg className={`ld-spinner ${className}`} width={size} height={size} viewBox="0 0 24 24" {...a11y(label)}>
      <circle cx="12" cy="12" r="9.5" fill="none" stroke="currentColor" strokeWidth="3" opacity="0.22" />
      <circle className="ld-spinner-arc" cx="12" cy="12" r="9.5" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" />
    </svg>
  );
}

/** Three dots that rise in turn. */
export function Dots({ label, size = 5, className = "" }: LoaderProps) {
  return (
    <span className={`ld-dots ${className}`} style={{ ["--ld" as string]: `${size}px` }} {...a11y(label)}>
      <i />
      <i />
      <i />
    </span>
  );
}

/** Rings that spread out from a centre point, like a radar ping. */
export function Radar({ label, size = 56, className = "" }: LoaderProps) {
  return (
    <span className={`ld-radar ${className}`} style={{ width: size, height: size }} {...a11y(label)}>
      <i />
      <i />
      <i />
      <b />
    </span>
  );
}

/** Two dots circling a centre, for a connection to somewhere far away. */
export function Orbit({ label, size = 22, className = "" }: LoaderProps) {
  return (
    <span className={`ld-orbit ${className}`} style={{ width: size, height: size }} {...a11y(label)}>
      <i />
      <i />
      <b />
    </span>
  );
}

/** Grey blocks with a moving sheen, in the shape of the content to come. */
export function Skeleton({ width = "100%", height = 12, round = false, style }: { width?: number | string; height?: number | string; round?: boolean; style?: CSSProperties }) {
  return <span className={`ld-skeleton ${round ? "round" : ""}`} style={{ width, height, ...style }} aria-hidden />;
}

/** Rows of skeletons shaped like the app's list rows. */
export function SkeletonRows({ rows = 3, label = "Loading", action = true }: { rows?: number; label?: string; action?: boolean }) {
  return (
    <div className="ld-rows" role="status" aria-label={label}>
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="row ld-row" style={{ ["--i" as string]: i }}>
          <div className="row-main">
            <Skeleton width={`${46 - i * 7}%`} height={13} />
            <Skeleton width={`${28 + i * 5}%`} height={10} />
          </div>
          {action && <Skeleton width={64} height={28} />}
        </div>
      ))}
    </div>
  );
}

/** A button label that swaps to a spinner and new text while the action runs. */
export function BusyLabel({ busy, busyText, children }: { busy: boolean; busyText: string; children: ReactNode }) {
  return busy ? (
    <span className="ld-busy">
      <Spinner />
      {busyText}
    </span>
  ) : (
    <>{children}</>
  );
}
