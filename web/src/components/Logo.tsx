import { useId } from "react";

/**
 * Umbra's mark (a solid shield with a dark eclipse and two flowing ribbons;
 * `icons/umbra-icon.svg`) with the wordmark beside it. The artwork has its
 * own colours: they stay the same in both themes, since the eclipse is
 * dark either way.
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
  const shield = `${id}-shield`;
  const ribbon = `${id}-ribbon`;
  const shadow = `${id}-shadow`;
  const tip = `${id}-tip`;
  const clip = `${id}-clip`;
  const outline =
    "M128 15 L221 53 Q226 55 226 62 L226 125 Q225 200 128 245 Q30 201 30 125 L30 62 Q30 55 35 53Z";
  return (
    <span className="inline-flex items-center gap-2.5 font-display text-[length:var(--wordmark-size)] font-bold tracking-[-0.01em]">
      {/* Cropped to the artwork, so the mark fills its square. */}
      <svg width={size} height={size} viewBox="18 10 214 240" aria-hidden="true">
        <defs>
          <linearGradient id={shield} x1="0" y1="0" x2="1" y2="0">
            <stop offset="0" stopColor="#9851fb" />
            <stop offset=".48" stopColor="#657cff" />
            <stop offset="1" stopColor="#08ddeb" />
          </linearGradient>
          <linearGradient id={ribbon} x1="0" y1="0" x2="1" y2="0">
            <stop offset="0" stopColor="#9652ff" />
            <stop offset=".5" stopColor="#427ff8" />
            <stop offset="1" stopColor="#00e1ef" />
          </linearGradient>
          <linearGradient id={shadow} x1="0" y1="0" x2=".85" y2="1">
            <stop offset="0" stopColor="#070615" />
            <stop offset="1" stopColor="#141031" />
          </linearGradient>
          <linearGradient id={tip} x1="0" y1="0" x2="1" y2="1">
            <stop offset="0" stopColor="#211b50" />
            <stop offset="1" stopColor="#070615" />
          </linearGradient>
          <clipPath id={clip}>
            <path d={outline} />
          </clipPath>
        </defs>
        <path d={outline} fill={`url(#${shield})`} />
        <g clipPath={`url(#${clip})`}>
          <circle cx="125" cy="125" r="88" fill={`url(#${shadow})`} />
          <path
            d="M92 219 Q145 221 198 157 Q180 214 128 245 Q107 234 92 219Z"
            fill={`url(#${tip})`}
          />
        </g>
        <path
          d="M23 162 Q47 181 91 165 Q133 150 183 135 Q203 130 213 129 Q169 146 128 174 Q61 217 25 173 Q22 168 23 162Z"
          fill={`url(#${ribbon})`}
        />
        <path
          d="M42 187 Q70 199 111 180 Q155 163 203 140 Q163 176 129 195 Q76 223 49 198Z"
          fill={`url(#${ribbon})`}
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
