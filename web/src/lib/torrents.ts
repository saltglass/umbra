import {
  ArrowDown,
  ArrowUp,
  CircleAlert,
  Clock,
  FileX,
  HardDrive,
  type LucideIcon,
  Magnet,
  Pause,
  RefreshCw,
  Shield,
  Truck,
} from "lucide-react";
import type { components } from "@/api/schema";
import type { ProgressTone } from "@/components/ui/progress";
import { bytes } from "@/lib/format";

export type Torrent = components["schemas"]["Torrent"];
export type TorrentState = components["schemas"]["TorrentState"];

/**
 * How each state shows (the design's L, IC and BAR tables): its words, its
 * icon, the colour of its status text and its progress bar.
 */
export const states: Record<
  TorrentState,
  { label: string; icon: LucideIcon; text: string; bar: ProgressTone }
> = {
  downloading: { label: "Downloading", icon: ArrowDown, text: "text-down", bar: "downloading" },
  seeding: { label: "Seeding", icon: ArrowUp, text: "text-ok", bar: "seeding" },
  paused: { label: "Paused", icon: Pause, text: "text-fg-3", bar: "paused" },
  queued: { label: "Queued", icon: Clock, text: "text-fg-2", bar: "paused" },
  checking: { label: "Checking", icon: RefreshCw, text: "text-warn", bar: "checking" },
  fetchingDetails: {
    label: "Fetching details",
    icon: Magnet,
    text: "text-accent-text",
    bar: "downloading",
  },
  error: { label: "Error", icon: CircleAlert, text: "text-bad", bar: "error" },
  waitingForVpn: { label: "Waiting for VPN", icon: Shield, text: "text-warn", bar: "paused" },
  waitingForSpace: {
    label: "Waiting for disk space",
    icon: HardDrive,
    text: "text-warn",
    bar: "paused",
  },
  moving: { label: "Moving", icon: Truck, text: "text-warn", bar: "checking" },
  missingFiles: { label: "Files missing", icon: FileX, text: "text-warn", bar: "paused" },
};

/**
 * Why a download waits for disk space, in a line: "Needs 12.3 GB; 8.0 GB
 * free, 5.0 GB kept free", adding "and 4.0 GB for other downloads" when the
 * room is theirs. It starts by itself once there's room.
 */
export function spaceLine(t: Torrent): string | undefined {
  const w = t.spaceWait;
  if (t.state !== "waitingForSpace" || !w) return undefined;
  const line = `Needs ${bytes(w.need)}; ${bytes(w.free)} free, ${bytes(w.keep)} kept free`;
  return w.others > 0 ? `${line} and ${bytes(w.others)} for other downloads` : line;
}

/**
 * The line under a torrent's name, and its colour: what went wrong (red),
 * where its files went (amber: something outside Umbra moved or deleted
 * them, often an app that imported them; nothing is broken), or why it
 * waits for disk space.
 */
export function noteOf(t: Torrent): { text: string; tone: string } | undefined {
  if (t.state === "error" && t.error) return { text: t.error, tone: "text-bad" };
  if (t.state === "missingFiles" && t.error) return { text: t.error, tone: "text-warn" };
  const space = spaceLine(t);
  return space ? { text: space, tone: "text-warn" } : undefined;
}

/**
 * How many peers a torrent is connected to, seeds included: the Peers
 * tab's number, which counts the rows it lists. `peers` alone is only the
 * ones still downloading (as qBittorrent counts them), so a download
 * connected only to seeds showed "Peers 0" over a full list.
 */
export function connected(t: Torrent): number {
  return t.seeds + t.peers;
}

/**
 * The swarm's total to show beside the connected count ("7 of 12"), or
 * none. The total is only what the trackers last said, so it can be lower
 * than what Umbra is connected to (peers found through the DHT, peer
 * exchange or coming in, or a tracker that gives no counts); "7 of 0" read
 * as a bug, so then only the connected count shows. The qBittorrent API
 * still sends the trackers' figure, as qBittorrent does.
 */
export function swarmTotal(connected: number, total: number): number | undefined {
  return total >= connected ? total : undefined;
}

// ---- the sidebar's filters

export type StatusFilter = "all" | "downloading" | "seeding" | "paused" | "queued" | "errors";

export const statusFilters: { id: StatusFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "downloading", label: "Downloading" },
  { id: "seeding", label: "Seeding" },
  { id: "paused", label: "Paused" },
  { id: "queued", label: "Queued" },
  { id: "errors", label: "Errors" },
];

/**
 * Which status a torrent counts under. Waiting for disk space is queued;
 * missing files count under Errors, where someone would look for them.
 * Checking, moving and waiting for the VPN count as downloading while unfinished and as seeding once finished,
 * which is where the person would look for them.
 */
export function statusOf(t: Torrent): Exclude<StatusFilter, "all"> {
  switch (t.state) {
    case "error":
    case "missingFiles":
      return "errors";
    case "paused":
      return "paused";
    case "queued":
    case "waitingForSpace":
      return "queued";
    case "seeding":
      return "seeding";
    case "downloading":
    case "fetchingDetails":
      return "downloading";
    default:
      return t.progress >= 1 ? "seeding" : "downloading";
  }
}

/**
 * The list's filter, as it sits in the address: a status, or one category,
 * tag or tracker. "" for a category or tracker is "none".
 */
export type Filter =
  | { kind: "status"; status: StatusFilter }
  | { kind: "category" | "tag" | "tracker"; value: string };

export function parseFilter(s: string | undefined): Filter {
  const [kind, ...rest] = (s ?? "").split(":");
  const value = rest.join(":");
  if (kind === "category" || kind === "tag" || kind === "tracker") return { kind, value };
  const status = statusFilters.find((f) => f.id === kind)?.id;
  return { kind: "status", status: status ?? "all" };
}

export function filterKey(f: Filter): string {
  return f.kind === "status" ? f.status : `${f.kind}:${f.value}`;
}

export function matches(t: Torrent, f: Filter, query: string): boolean {
  if (query && !t.name.toLowerCase().includes(query.toLowerCase())) return false;
  switch (f.kind) {
    case "status":
      return f.status === "all" || statusOf(t) === f.status;
    case "category":
      return t.category === f.value;
    case "tag":
      return t.tags.includes(f.value);
    case "tracker":
      return (t.tracker ?? "") === f.value;
  }
}

/** What the sidebar counts: each status, category, tag and tracker. */
export type Counts = {
  status: Record<StatusFilter, number>;
  categories: Map<string, number>;
  tags: Map<string, number>;
  trackers: Map<string, number>;
};

export function countAll(list: Torrent[]): Counts {
  const c: Counts = {
    status: { all: list.length, downloading: 0, seeding: 0, paused: 0, queued: 0, errors: 0 },
    categories: new Map(),
    tags: new Map(),
    trackers: new Map(),
  };
  const add = (m: Map<string, number>, k: string) => m.set(k, (m.get(k) ?? 0) + 1);
  for (const t of list) {
    c.status[statusOf(t)]++;
    if (t.category) add(c.categories, t.category);
    for (const tag of t.tags) add(c.tags, tag);
    if (t.tracker) add(c.trackers, t.tracker);
  }
  return c;
}

/** A map's keys, sorted by name. */
export function sortedKeys(m: Map<string, number>): string[] {
  return [...m.keys()].sort((a, b) => a.localeCompare(b));
}

// ---- sorting

export type ColumnId = components["schemas"]["ColumnId"];

/** The value a column sorts by. */
const sortValue: Record<ColumnId, (t: Torrent) => string | number> = {
  name: (t) => t.name.toLowerCase(),
  size: (t) => t.size,
  progress: (t) => t.progress,
  status: (t) => states[t.state].label,
  downSpeed: (t) => t.downSpeed,
  upSpeed: (t) => t.upSpeed,
  // Unknown ETAs last, going up.
  eta: (t) => t.etaSeconds ?? Number.POSITIVE_INFINITY,
  ratio: (t) => t.ratio,
  category: (t) => t.category.toLowerCase(),
  tags: (t) => t.tags.join(",").toLowerCase(),
  addedAt: (t) => t.addedAt,
  seeds: (t) => t.seeds,
  peers: (t) => t.peers,
  downloaded: (t) => t.downloaded,
  uploaded: (t) => t.uploaded,
  seedTime: (t) => t.seedTimeSeconds,
  tracker: (t) => (t.tracker ?? "").toLowerCase(),
  savePath: (t) => t.savePath.toLowerCase(),
  completedAt: (t) => t.completedAt ?? "",
  queuePosition: (t) => t.queuePosition || Number.POSITIVE_INFINITY,
};

export type Sort = { column: ColumnId; desc: boolean };

/** A new list sorted; ties go by name, so the order is stable. */
export function sortTorrents(list: Torrent[], sort: Sort): Torrent[] {
  const key = sortValue[sort.column];
  const dir = sort.desc ? -1 : 1;
  return [...list].sort((a, b) => {
    const x = key(a);
    const y = key(b);
    if (x < y) return -dir;
    if (x > y) return dir;
    return a.name.localeCompare(b.name) || a.hash.localeCompare(b.hash);
  });
}

/**
 * The Remove dialog's words for its two choices. A torrent made in Umbra
 * from the person's own files (`madeFromOwnFiles`) seeds from those files,
 * so deleting them deletes their originals, not a download: the words say
 * so whenever one of the chosen torrents is like that.
 */
export function removeWording(ts: Torrent[]): { keep: string; delete: string } {
  const own = ts.filter((t) => t.madeFromOwnFiles).length;
  if (own === 0) {
    return {
      keep: "Stops sharing and removes it from Umbra. The downloaded files stay on disk.",
      delete: "Also deletes the downloaded data from disk. This can’t be undone.",
    };
  }
  if (own === ts.length) {
    return {
      keep: "Stops sharing and removes it from Umbra. Your original files stay where they are.",
      delete: `Also deletes the files from disk. These are your original files, not ${
        own === 1 ? "a download" : "downloads"
      }. This can’t be undone.`,
    };
  }
  return {
    keep: "Stops sharing and removes them from Umbra. The files stay on disk.",
    delete: `Also deletes the files from disk. ${own} of these were made from your own files: those are your originals, not downloads. This can’t be undone.`,
  };
}
