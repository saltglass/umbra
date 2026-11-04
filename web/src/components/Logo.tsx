import { useId } from "react";

/**
 * Umbra's mark (a solid shield with a dark eclipse and two flowing ribbons;
 * `icons/umbra-icon.svg`) with the wordmark beside it, in the accent
 * colour (a person's own too), its eclipse in --logo-shadow (tokens.css:
 * the ground's colour when dark, the ink's when light). The favicon and app
 * icons keep the original colours: a browser tab can't know the theme.
 */
export function Logo({
  size = 28,
  wordmark = true,
  note,
}: {
  size?: number;
  wordmark?: boolean;
  /** A small line under the name (the top bars put the version there). */
  note?: string;
}) {
  // Each logo on a page needs its own gradient and clip ids.
  const id = useId();
  const shadow = `${id}-shadow`;
  const tip = `${id}-tip`;
  const clip = `${id}-clip`;
  // The ribbons a shade lighter than the shield, so they show where they cross it.
  const ribbonFill = { fill: "color-mix(in srgb, var(--accent) 82%, white)" };
  const outline =
    "M128 15 L221 53 Q226 55 226 62 L226 125 Q225 200 128 245 Q30 201 30 125 L30 62 Q30 55 35 53Z";
  return (
    <span className="inline-flex items-center gap-2.5 font-display text-[length:var(--wordmark-size)] font-bold tracking-[-0.01em]">
      {/* Cropped to the artwork, so the mark fills its square. */}
      <svg width={size} height={size} viewBox="18 10 214 240" aria-hidden="true">
        <defs>
          <linearGradient id={shadow} x1="0" y1="0" x2=".85" y2="1">
            <stop offset="0" style={{ stopColor: "var(--logo-shadow)" }} />
            <stop
              offset="1"
              style={{ stopColor: "color-mix(in srgb, var(--logo-shadow) 85%, var(--accent))" }}
            />
          </linearGradient>
          <linearGradient id={tip} x1="0" y1="0" x2="1" y2="1">
            <stop
              offset="0"
              style={{ stopColor: "color-mix(in srgb, var(--logo-shadow) 75%, var(--accent))" }}
            />
            <stop offset="1" style={{ stopColor: "var(--logo-shadow)" }} />
          </linearGradient>
          <clipPath id={clip}>
            <path d={outline} />
          </clipPath>
        </defs>
        <path d={outline} style={{ fill: "var(--accent)" }} />
        <g clipPath={`url(#${clip})`}>
          <circle cx="125" cy="125" r="88" fill={`url(#${shadow})`} />
          <path
            d="M92 219 Q145 221 198 157 Q180 214 128 245 Q107 234 92 219Z"
            fill={`url(#${tip})`}
          />
        </g>
        <path
          d="M23 162 Q47 181 91 165 Q133 150 183 135 Q203 130 213 129 Q169 146 128 174 Q61 217 25 173 Q22 168 23 162Z"
          style={ribbonFill}
        />
        <path
          d="M42 187 Q70 199 111 180 Q155 163 203 140 Q163 176 129 195 Q76 223 49 198Z"
          style={ribbonFill}
        />
      </svg>
      {wordmark &&
        (note ? (
          <span className="flex flex-col gap-[3px] leading-none">
            <span>Umbra</span>
            <span className="font-mono text-[10.5px] font-normal tracking-normal text-fg-3">
              {note}
            </span>
          </span>
        ) : (
          <span>Umbra</span>
        ))}
    </span>
  );
}
