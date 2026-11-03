import { cn } from "@/lib/utils";

/**
 * The thin progress bar (umbra.css .pbar), and the progress line under a
 * torrent's name (M7). The accent (Classic's gradient) is only for a
 * downloading torrent; finished ones are the seeding green, paused grey,
 * checking amber, broken red. Its ends are square in Paper, round in
 * Classic (tokens.css → --bar-radius).
 */
const fills = {
  downloading: "bg-grad",
  seeding: "bg-seedbar",
  paused: "bg-fg-3",
  checking: "bg-warn",
  error: "bg-bad",
} as const;

const heights = { xs: "h-[3px]", default: "h-1", big: "h-2.5" } as const;
const ends = "rounded-[var(--bar-radius)]";

export type ProgressTone = keyof typeof fills;

export function ProgressBar({
  value,
  tone = "downloading",
  size = "default",
  label,
  className,
}: {
  /** 0 to 1. */
  value: number;
  tone?: ProgressTone;
  size?: keyof typeof heights;
  /** What the bar measures, for screen readers ("Progress"). */
  label: string;
  className?: string;
}) {
  const pct = Math.round(Math.min(Math.max(value, 0), 1) * 1000) / 10;
  return (
    <div
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={pct}
      className={cn("min-w-6 flex-1 overflow-hidden bg-track", ends, heights[size], className)}
    >
      <div className={cn("h-full", ends, fills[tone])} style={{ width: `${pct}%` }} />
    </div>
  );
}
