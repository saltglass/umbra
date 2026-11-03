/**
 * How numbers read in the UI, as the design writes them: sizes with one
 * decimal ("31.0 GB", "860 KB/s"), counted in 1024s as qBittorrent does
 * and as the speed limits are set (a 5 MB/s limit shows as 5 MB/s), short ETAs ("41m",
 * "2h 05m"), and dates relative to today ("Today 09:12", "Yesterday",
 * "26 Oct"). A dash stands for "nothing to show".
 */

export const dash = "—";

const units = ["B", "KB", "MB", "GB", "TB", "PB"];

/** Bytes as "31.0 GB" (1 KB = 1024 bytes). */
export function bytes(n: number | undefined | null): string {
  if (n == null || !Number.isFinite(n) || n < 0) return dash;
  if (n < 1000) return `${Math.round(n)} B`;
  let v = n;
  let u = 0;
  while (v >= 999.95 && u < units.length - 1) {
    v /= 1024;
    u++;
  }
  // KB, and anything from 100 up, without a decimal ("860 KB", "734 MB");
  // the rest with one ("31.0 GB"), so a value fits its column.
  return u === 1 || v >= 99.95 ? `${Math.round(v)} ${units[u]}` : `${v.toFixed(1)} ${units[u]}`;
}

/** Bytes per second as "8.4 MB/s"; zero is a dash in the list. */
export function speed(n: number | undefined, zero = dash): string {
  if (!n || n <= 0) return zero;
  return `${bytes(n)}/s`;
}

/** Seconds left as "41m", "2h 05m", "3d 4h"; unknown is a dash. */
export function eta(secs: number | undefined | null): string {
  if (secs == null || !Number.isFinite(secs) || secs < 0) return dash;
  if (secs < 60) return `${Math.max(1, Math.round(secs))}s`;
  const m = Math.round(secs / 60);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h ${String(m % 60).padStart(2, "0")}m`;
  const d = Math.floor(h / 24);
  return d < 100 ? `${d}d ${h % 24}h` : "∞";
}

/** A length of time as "3d 4h", "2h 05m", "41m" (seed time). */
export function duration(secs: number | undefined): string {
  if (!secs || secs < 60) return secs ? `${Math.round(secs)}s` : dash;
  return eta(secs);
}

export function ratio(r: number | undefined): string {
  if (r == null || !Number.isFinite(r)) return "∞";
  return r.toFixed(2);
}

/** 0.341 as "34%"; 1 as "100%". */
export function percent(p: number): string {
  return `${Math.floor(Math.min(Math.max(p, 0), 1) * 100)}%`;
}

const time = new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit" });
const dayMonth = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short" });
const dayMonthYear = new Intl.DateTimeFormat(undefined, {
  day: "numeric",
  month: "short",
  year: "numeric",
});
const full = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });

/** A date in the list: "Today 09:12", "Yesterday", "26 Oct", "26 Oct 2025". */
export function shortDate(iso: string | undefined, now = new Date()): string {
  if (!iso) return dash;
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return dash;
  const startOfDay = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const days = Math.round((startOfDay(now) - startOfDay(d)) / 86_400_000);
  if (days === 0) return `Today ${time.format(d)}`;
  if (days === 1) return "Yesterday";
  return d.getFullYear() === now.getFullYear() ? dayMonth.format(d) : dayMonthYear.format(d);
}

/** A date in full, for the General tab: "28 Oct 2026, 09:12". */
export function longDate(iso: string | undefined): string {
  if (!iso) return dash;
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? dash : full.format(d);
}

/** "1,204": a count with thousands separators. */
export function count(n: number): string {
  return n.toLocaleString();
}
