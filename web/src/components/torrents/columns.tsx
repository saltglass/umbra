import type { ReactNode } from "react";
import { Tag } from "@/components/ui/badge";
import { ProgressBar } from "@/components/ui/progress";
import { bytes, dash, duration, eta, percent, ratio, shortDate, speed } from "@/lib/format";
import { type ColumnId, noteOf, states, swarmTotal, type Torrent } from "@/lib/torrents";
import { cn } from "@/lib/utils";

/**
 * The torrent list's columns (PLAN.md, UI design → List). Each has its
 * header (the Columns menu's name may be longer), a default width, its
 * alignment, and how a cell shows.
 */
export type Column = {
  id: ColumnId;
  header: string;
  /** In the Columns menu, when different from the header. */
  menuLabel?: string;
  width: number;
  /** Numbers line up on the right. */
  right?: boolean;
  /** The name column takes the room that's left (at least its width). */
  grow?: boolean;
  cell: (t: Torrent) => ReactNode;
};

/** Text, in the plain colour of the list. */
const muted = (s: string) => <span className="truncate text-fg-2">{s}</span>;
/** A figure (size, speed, time): in the Numbers font, its digits lined up. */
const figure = (s: string, plain = false) => (
  <span className={cn("truncate font-mono text-xs tabular-nums", !plain && "text-fg-2")}>{s}</span>
);

/** "7 (12)": connected, and the swarm's total when it means something. */
const withTotal = (n: number, total: number) => {
  const of = swarmTotal(n, total);
  return of != null ? `${n} (${of})` : `${n}`;
};

/** A running torrent's speed; a stopped one shows a dash. */
function liveSpeed(t: Torrent, v: number) {
  return t.state === "waitingForVpn" || t.state === "waitingForSpace" ? dash : speed(v);
}

export const columns: Column[] = [
  {
    id: "name",
    header: "Name",
    width: 220,
    grow: true,
    // The name, a note when there is one, and the torrent's progress as a
    // line under them (every look: M7, Dan 2026-11-03).
    cell: (t) => (
      <span className="flex w-full min-w-0 flex-col justify-center">
        <span className="truncate font-medium" title={t.name}>
          {t.name}
        </span>
        {noteOf(t) && (
          <span className={cn("truncate text-xs", noteOf(t)?.tone)} title={noteOf(t)?.text}>
            {noteOf(t)?.text}
          </span>
        )}
        <ProgressBar
          value={t.state === "fetchingDetails" ? 0 : t.progress}
          tone={states[t.state].bar}
          size="xs"
          label="Progress"
          className="mt-1.5 w-full flex-none"
        />
      </span>
    ),
  },
  {
    id: "size",
    header: "Size",
    width: 76,
    right: true,
    cell: (t) => figure(t.size > 0 ? bytes(t.size) : dash),
  },
  {
    // The line under the name shows it; this is the figure.
    id: "progress",
    header: "Progress",
    width: 92,
    right: true,
    cell: (t) => figure(t.state === "fetchingDetails" ? dash : percent(t.progress)),
  },
  {
    id: "status",
    header: "Status",
    width: 140,
    cell: (t) => {
      const s = states[t.state];
      return (
        <span className={cn("inline-flex min-w-0 items-center gap-1.5 font-medium", s.text)}>
          <s.icon className="size-3.5 flex-none" aria-hidden="true" />
          <span className="truncate" title={s.label}>
            {s.label}
          </span>
        </span>
      );
    },
  },
  {
    id: "downSpeed",
    header: "Down",
    menuLabel: "Down speed",
    width: 82,
    right: true,
    cell: (t) => figure(liveSpeed(t, t.downSpeed), true),
  },
  {
    id: "upSpeed",
    header: "Up",
    menuLabel: "Up speed",
    width: 82,
    right: true,
    cell: (t) => figure(liveSpeed(t, t.upSpeed), true),
  },
  { id: "eta", header: "ETA", width: 66, right: true, cell: (t) => figure(eta(t.etaSeconds)) },
  { id: "ratio", header: "Ratio", width: 58, right: true, cell: (t) => figure(ratio(t.ratio)) },
  { id: "category", header: "Category", width: 98, cell: (t) => muted(t.category || dash) },
  {
    id: "tags",
    header: "Tags",
    width: 110,
    cell: (t) => (
      <span className="flex min-w-0 gap-1 overflow-hidden">
        {t.tags.map((tag) => (
          <Tag key={tag}>{tag}</Tag>
        ))}
      </span>
    ),
  },
  { id: "addedAt", header: "Added", width: 118, cell: (t) => figure(shortDate(t.addedAt)) },
  {
    id: "seeds",
    header: "Seeds",
    width: 76,
    right: true,
    cell: (t) => figure(withTotal(t.seeds, t.seedsTotal)),
  },
  {
    id: "peers",
    header: "Peers",
    width: 76,
    right: true,
    cell: (t) => figure(withTotal(t.peers, t.peersTotal)),
  },
  {
    id: "downloaded",
    header: "Downloaded",
    width: 92,
    right: true,
    cell: (t) => figure(bytes(t.downloaded)),
  },
  {
    id: "uploaded",
    header: "Uploaded",
    width: 92,
    right: true,
    cell: (t) => figure(bytes(t.uploaded)),
  },
  {
    id: "seedTime",
    header: "Seed time",
    width: 82,
    right: true,
    cell: (t) => figure(duration(t.seedTimeSeconds)),
  },
  { id: "tracker", header: "Tracker", width: 150, cell: (t) => muted(t.tracker || dash) },
  {
    id: "savePath",
    header: "Save path",
    width: 180,
    cell: (t) => <span className="truncate font-mono text-xs text-fg-2">{t.savePath}</span>,
  },
  {
    id: "completedAt",
    header: "Completed",
    menuLabel: "Completed on",
    width: 118,
    cell: (t) => figure(shortDate(t.completedAt)),
  },
  {
    id: "queuePosition",
    header: "Queue",
    menuLabel: "Queue position",
    width: 64,
    right: true,
    cell: (t) => figure(t.queuePosition ? String(t.queuePosition) : dash),
  },
];

export const columnById = new Map(columns.map((c) => [c.id, c]));

/** The columns shown on a new install (PLAN.md: the default columns). */
export const defaultColumns: ColumnId[] = [
  "name",
  "size",
  "progress",
  "status",
  "downSpeed",
  "upSpeed",
  "eta",
  "ratio",
  "category",
  "tags",
  "addedAt",
];
