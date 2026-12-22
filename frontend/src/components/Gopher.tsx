// The clipboard gopher, drawn in SVG so it scales, animates with plain CSS
// and weighs a few kilobytes instead of a set of images.
//
// It is an original drawing. Gophers as Go's mascot come from the Go gopher
// by Renée French, licensed under Creative Commons Attribution 4.0
// (https://go.dev/blog/gopher); this one is our own character in that
// tradition, and the README credits her.
//
// Moods change the pose; the animations live in styles.css under "gopher".

export type GopherMood =
  | "idle" // breathing and blinking
  | "happy" // grabbed something: closed happy eyes, arms up
  | "carry" // holding an item in front
  | "shy" // covering its eyes: something private was not shared
  | "wave" // saying hello
  | "throw" // tossing an item to you
  | "sleepy"; // nothing to do

interface Props {
  mood?: GopherMood;
  size?: number;
  /** Where the eyes look, -1 (left) to 1 (right); 0 is straight ahead. */
  look?: number;
  /** Where the eyes look vertically, -1 (up) to 1 (down). */
  lookY?: number;
  className?: string;
  title?: string;
}

export default function Gopher({ mood = "idle", size = 120, look = 0, lookY = 0, className = "", title }: Props) {
  const eyesClosed = mood === "happy" || mood === "sleepy" || mood === "throw" || mood === "shy";
  return (
    <svg
      className={`gopher g-${mood} ${className}`}
      width={size}
      height={size * 1.1}
      viewBox="0 0 200 220"
      role={title ? "img" : undefined}
      aria-label={title}
      aria-hidden={title ? undefined : true}
      style={{ ["--look-x" as string]: `${look * 4}px`, ["--look-y" as string]: `${lookY * 3}px` }}
    >
      <ellipse className="g-shadow" cx="100" cy="212" rx="58" ry="6" />
      <g className="g-whole">
        <g className="g-feet">
          <ellipse cx="74" cy="203" rx="17" ry="9" className="g-paw" />
          <ellipse cx="126" cy="203" rx="17" ry="9" className="g-paw" />
        </g>

        <g className="g-head">
          <g className="g-ears">
            <circle cx="52" cy="50" r="15" className="g-fur" />
            <circle cx="52" cy="50" r="7" className="g-inner-ear" />
            <circle cx="148" cy="50" r="15" className="g-fur" />
            <circle cx="148" cy="50" r="7" className="g-inner-ear" />
          </g>
          <path
            className="g-fur g-body"
            d="M100 30 C148 30 168 68 168 118 C168 172 146 206 100 206 C54 206 32 172 32 118 C32 68 52 30 100 30 Z"
          />
          <ellipse cx="100" cy="158" rx="42" ry="40" className="g-belly" />
          <path className="g-tuft" d="M92 32 Q96 18 104 26 Q108 16 112 30" />

          <g className="g-eyes">
            {eyesClosed ? (
              <>
                <path className="g-eye-closed" d="M66 98 Q78 86 90 98" />
                <path className="g-eye-closed" d="M110 98 Q122 86 134 98" />
              </>
            ) : (
              <g className="g-eyes-open">
                <ellipse cx="78" cy="98" rx="11" ry="13" className="g-eye" />
                <ellipse cx="122" cy="98" rx="11" ry="13" className="g-eye" />
                <g className="g-pupils">
                  <circle cx="82" cy="92" r="4.2" className="g-shine" />
                  <circle cx="75" cy="104" r="2" className="g-shine" />
                  <circle cx="126" cy="92" r="4.2" className="g-shine" />
                  <circle cx="119" cy="104" r="2" className="g-shine" />
                </g>
              </g>
            )}
          </g>

          <ellipse cx="61" cy="124" rx="11" ry="6.5" className="g-blush" />
          <ellipse cx="139" cy="124" rx="11" ry="6.5" className="g-blush" />

          <ellipse cx="100" cy="124" rx="21" ry="15" className="g-snout" />
          <path className="g-nose" d="M93 115 Q100 111 107 115 Q107 121 100 123 Q93 121 93 115 Z" />
          <path className="g-mouth" d="M100 123 L100 127 M92 127 Q96 131 100 127 Q104 131 108 127" />
          <g className="g-teeth">
            <rect x="93.5" y="129" width="6.5" height="9" rx="2" />
            <rect x="100" y="129" width="6.5" height="9" rx="2" />
          </g>
        </g>

        <g className="g-arm g-arm-l">
          <ellipse cx="38" cy="140" rx="11" ry="20" className="g-fur" transform="rotate(18 38 140)" />
        </g>
        <g className="g-arm g-arm-r">
          <ellipse cx="162" cy="140" rx="11" ry="20" className="g-fur" transform="rotate(-18 162 140)" />
        </g>
      </g>
    </svg>
  );
}
