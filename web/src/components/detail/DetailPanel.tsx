import { useQuery } from "@tanstack/react-query";
import {
  ChevronDown,
  ChevronUp,
  CircleCheck,
  Copy,
  FolderOpen,
  Layers,
  Trash2,
} from "lucide-react";
import { type ReactNode, type PointerEvent as ReactPointerEvent, useState } from "react";
import { toast } from "sonner";
import type { components } from "@/api/schema";
import { Badge, Tag } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ProgressBar } from "@/components/ui/progress";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { showInFolder } from "@/hooks/files";
import { filesQuery, limitsQuery, trackersQuery, useTorrentAction } from "@/hooks/torrents";
import { bytes, dash, eta, longDate, percent, ratio, speed } from "@/lib/format";
import { connected, noteOf, states, swarmTotal, type Torrent } from "@/lib/torrents";
import { cn } from "@/lib/utils";
import { platform } from "@/platform";
import { FilesTab, PeersTab, TrackersTab } from "./DetailTabs";

/**
 * The bottom detail panel (umbra.css .resize, .detail, .tabs, .dbody):
 * General, Trackers, Peers and Files for the torrent last clicked, or a
 * summary when several are selected. Drag its top edge to resize it; the
 * height and whether it's open are saved with the preferences.
 */
export type DetailTab = "general" | "trackers" | "peers" | "files";

export function DetailPanel({
  torrent,
  selected,
  tab,
  onTab,
  height,
  onHeight,
  open,
  onOpen,
  onRemove,
}: {
  /** The torrent shown, when one is (the focused one). */
  torrent?: Torrent;
  /** All the selected torrents, for the summary. */
  selected: Torrent[];
  tab: DetailTab;
  onTab: (t: DetailTab) => void;
  height: number;
  onHeight: (h: number) => void;
  open: boolean;
  onOpen: (open: boolean) => void;
  /** Opens the Remove dialog for a torrent (offered when its files are missing). */
  onRemove: (t: Torrent) => void;
}) {
  const [drag, setDrag] = useState<number>();
  const shown = drag ?? height;
  const one = selected.length <= 1 ? torrent : undefined;
  const hash = one?.hash ?? "";
  const trackers = useQuery({ ...trackersQuery(hash), enabled: open && !!one });
  const files = useQuery({ ...filesQuery(hash), enabled: open && !!one });

  const startResize = (e: ReactPointerEvent) => {
    e.preventDefault();
    const startY = e.clientY;
    const el = e.currentTarget as HTMLElement;
    el.setPointerCapture(e.pointerId);
    let h = height;
    const move = (ev: PointerEvent) => {
      h = Math.round(
        Math.min(Math.max(height - (ev.clientY - startY), 120), window.innerHeight - 200),
      );
      setDrag(h);
    };
    const up = () => {
      el.removeEventListener("pointermove", move);
      el.removeEventListener("pointerup", up);
      setDrag(undefined);
      if (h !== height) onHeight(h);
    };
    el.addEventListener("pointermove", move);
    el.addEventListener("pointerup", up);
  };

  const tabButton = (id: DetailTab, label: string, n?: number) => (
    <TabsTrigger value={id} onClick={() => !open && onOpen(true)}>
      {label}
      {n != null && <Badge size="sm">{n.toLocaleString()}</Badge>}
    </TabsTrigger>
  );

  return (
    <>
      {open && (
        <div
          aria-hidden="true"
          title="Drag to resize"
          onPointerDown={startResize}
          className="rule-t flex h-[9px] flex-none cursor-ns-resize items-center justify-center bg-panel after:h-[3px] after:w-9 after:rounded-xs after:bg-border-2"
        />
      )}
      <Tabs
        value={tab}
        onValueChange={(v) => onTab(v as DetailTab)}
        className={cn("flex min-h-0 flex-none flex-col bg-panel", !open && "rule-t")}
        style={open ? { height: shown } : undefined}
      >
        {/* The collapse button sits beside the tab list, not in it: a
            screen reader expects only tabs inside a tab list. */}
        <div className="flex h-9 flex-none items-end border-b border-border pr-2.5">
          <TabsList aria-label="Details" className="flex-1 border-b-0">
            {tabButton("general", "General")}
            {tabButton("trackers", "Trackers", one ? trackers.data?.trackers.length : undefined)}
            {tabButton("peers", "Peers", one ? connected(one) : undefined)}
            {tabButton("files", "Files", one ? files.data?.files.length : undefined)}
          </TabsList>
          <Button
            variant="ghost"
            size="icon"
            className="mb-[3px]"
            aria-label={open ? "Collapse panel" : "Open panel"}
            aria-expanded={open}
            onClick={() => onOpen(!open)}
          >
            {open ? <ChevronDown aria-hidden="true" /> : <ChevronUp aria-hidden="true" />}
          </Button>
        </div>
        {/* The open tab always has its panel in the page (hidden while
            collapsed), so the tab's aria-controls points at something. */}
        {!open ? (
          <TabsContent value={tab} hidden />
        ) : selected.length > 1 || !one ? (
          <TabsContent value={tab} className="flex flex-col">
            {selected.length > 1 ? (
              <BulkSummary selected={selected} />
            ) : (
              <Placeholder>Select a torrent to see its details.</Placeholder>
            )}
          </TabsContent>
        ) : (
          <>
            <TabsContent value="general" className="overflow-auto px-4 py-3.5">
              <GeneralTab t={one} onRemove={onRemove} />
            </TabsContent>
            <TabsContent value="trackers" className="overflow-auto px-4 pt-2">
              <TrackersTab t={one} list={trackers.data} />
            </TabsContent>
            <TabsContent value="peers" className="overflow-auto px-4 pt-1.5">
              <PeersTab t={one} active={tab === "peers"} />
            </TabsContent>
            <TabsContent value="files" className="overflow-auto px-4 pt-1.5">
              <FilesTab t={one} files={files.data?.files} />
            </TabsContent>
          </>
        )}
      </Tabs>
    </>
  );
}

function Placeholder({ children }: { children: ReactNode }) {
  return <div className="flex flex-1 items-center justify-center text-fg-3">{children}</div>;
}

function BulkSummary({ selected }: { selected: Torrent[] }) {
  const sum = (f: (t: Torrent) => number) => selected.reduce((s, t) => s + f(t), 0);
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-1.5 text-fg-2">
      <Layers className="size-5" aria-hidden="true" />
      <div className="font-semibold text-fg">{selected.length} torrents selected</div>
      <div className="font-mono text-xs tabular-nums">
        {bytes(sum((t) => t.size))} total · ↓{" "}
        {speed(
          sum((t) => t.downSpeed),
          "0 B/s",
        )}{" "}
        · ↑{" "}
        {speed(
          sum((t) => t.upSpeed),
          "0 B/s",
        )}
      </div>
      <div className="text-fg-3">Select a single torrent to see its details.</div>
    </div>
  );
}

function GeneralTab({ t, onRemove }: { t: Torrent; onRemove: (t: Torrent) => void }) {
  const s = states[t.state];
  const act = useTorrentAction();
  const note = noteOf(t);
  const have = t.size * t.progress;
  const stopped =
    t.state === "paused" ||
    t.state === "queued" ||
    t.state === "waitingForVpn" ||
    t.state === "waitingForSpace" ||
    t.state === "missingFiles";
  return (
    <div>
      <div className="flex items-center gap-2.5">
        <s.icon className={cn("size-4 flex-none", s.text)} aria-hidden="true" />
        {/* The chosen torrent's name is a heading (the Headings font). */}
        <strong className="min-w-0 truncate font-display text-[17px] font-semibold">
          {t.name}
        </strong>
      </div>
      <div className="mt-2.5 mb-3.5">
        <ProgressBar value={t.progress} tone={s.bar} size="big" label="Progress" />
        <div className="mt-[7px] flex flex-wrap items-center justify-between gap-2">
          <span className="font-mono text-[13px] font-medium tabular-nums">
            {t.state === "fetchingDetails"
              ? "Fetching details…"
              : `${percent(t.progress)} · ${bytes(have)} of ${bytes(t.size)}${t.etaSeconds ? ` · ETA ${eta(t.etaSeconds)}` : ""}`}
          </span>
          <span className={cn("text-fg-2 tabular-nums", !stopped && "font-mono text-xs")}>
            {stopped
              ? s.label
              : `↓ ${speed(t.downSpeed, "0 B/s")} · ↑ ${speed(t.upSpeed, "0 B/s")}`}
          </span>
        </div>
        {note && <p className={cn("mt-1.5 mb-0", note.tone)}>{note.text}</p>}
        {t.state === "paused" && t.error && <p className="mt-1.5 mb-0 text-fg-2">{t.error}</p>}
        {t.state === "missingFiles" && (
          <div className="mt-2.5 flex flex-wrap gap-1.5">
            <Button
              onClick={() => act.mutate({ action: "recheck", hashes: [t.hash] })}
              disabled={act.isPending}
            >
              <CircleCheck aria-hidden="true" />
              Download again
            </Button>
            <Button variant="dangerGhost" onClick={() => onRemove(t)}>
              <Trash2 aria-hidden="true" />
              Remove
            </Button>
          </div>
        )}
      </div>
      <GeneralFacts t={t} />
    </div>
  );
}

/** The General tab's facts (folder, dates, ratio, peers, tags, hash). */
export function GeneralFacts({ t }: { t: Torrent }) {
  const copyHash = async () => {
    try {
      await navigator.clipboard.writeText(t.hash);
      toast.success("Info hash copied");
    } catch {
      toast.error("The browser didn't allow copying.");
    }
  };
  return (
    <dl className="m-0 grid grid-cols-2 gap-x-6 gap-y-3 sm:grid-cols-3 xl:grid-cols-6">
      <Fact label="Save folder" wide>
        <span className="flex min-w-0 items-center gap-1.5">
          <span className="truncate font-mono text-xs" title={t.savePath}>
            {t.savePath}
          </span>
          {platform().shell && t.state !== "fetchingDetails" && (
            <Button
              variant="ghost"
              size="icon"
              className="size-5 flex-none"
              aria-label="Show in folder"
              title="Show in folder"
              onClick={() => void showInFolder(t.hash)}
            >
              <FolderOpen className="!size-3.5" aria-hidden="true" />
            </Button>
          )}
        </span>
      </Fact>
      <Fact label="Added" figure>
        {longDate(t.addedAt)}
      </Fact>
      <Fact label="Completed" figure>
        {t.completedAt ? longDate(t.completedAt) : <span className="text-fg-3">Not yet</span>}
      </Fact>
      <Fact label="Ratio" figure>
        {ratio(t.ratio)}
      </Fact>
      <Fact label="Seeds" figure>
        <OfTotal n={t.seeds} total={t.seedsTotal} />
      </Fact>
      <Fact label="Downloaded" figure>
        {bytes(t.downloaded)}
      </Fact>
      <Fact label="Uploaded" figure>
        {bytes(t.uploaded)}
      </Fact>
      <Fact label="Peers" figure>
        <OfTotal n={t.peers} total={t.peersTotal} />
      </Fact>
      <Fact label="Category">{t.category || dash}</Fact>
      <Fact label="Limits" span={3}>
        <LimitsInForce t={t} />
      </Fact>
      <Fact label="Tags" wide>
        {t.tags.length ? (
          <span className="flex gap-1">
            {t.tags.map((tag) => (
              <Tag key={tag}>{tag}</Tag>
            ))}
          </span>
        ) : (
          dash
        )}
      </Fact>
      <Fact label="Info hash" span={3}>
        <span className="flex min-w-0 items-center gap-1">
          <span className="truncate font-mono text-xs text-fg-2">{t.hash}</span>
          <Button
            variant="ghost"
            size="icon"
            className="size-6"
            aria-label="Copy info hash"
            onClick={copyHash}
          >
            <Copy className="!size-3.5" aria-hidden="true" />
          </Button>
        </span>
      </Fact>
    </dl>
  );
}

/**
 * The limits a torrent works to, and where each comes from: "Ratio 2 (the
 * category radarr) · ↓ 0.5 MB/s (its own)". Set in its Limits dialog.
 */
function LimitsInForce({ t }: { t: Torrent }) {
  const { data } = useQuery(limitsQuery(t.hash));
  if (!data?.inForce) return dash;
  const f = data.inForce;
  const from = (s: components["schemas"]["LimitSource"]) =>
    s === "torrent"
      ? "its own"
      : s === "category"
        ? `the category ${data.category}`
        : "Settings → Seeding";
  const mb = (kb: number) => `${Math.round((kb / 1024) * 10) / 10} MB/s`;
  const words: string[] = [];
  if (f.ratio != null) words.push(`Ratio ${f.ratio} (${from(f.from.ratio)})`);
  if (f.seedingMinutes != null)
    words.push(
      `Seeding ${Math.round((f.seedingMinutes / 60) * 100) / 100} h (${from(f.from.seedingMinutes)})`,
    );
  if (f.inactiveMinutes != null)
    words.push(`Inactive ${f.inactiveMinutes} min (${from(f.from.inactiveMinutes)})`);
  if (f.downloadLimitKBs)
    words.push(`↓ ${mb(f.downloadLimitKBs)} (${from(f.from.downloadLimitKBs)})`);
  if (f.uploadLimitKBs) words.push(`↑ ${mb(f.uploadLimitKBs)} (${from(f.from.uploadLimitKBs)})`);
  if (!words.length) return <span className="text-fg-3">None</span>;
  const text = words.join(" · ");
  return <span title={text}>{text}</span>;
}

/** "7 of 12": connected, and the swarm's total when it means something. */
function OfTotal({ n, total }: { n: number; total: number }) {
  const of = swarmTotal(n, total);
  return (
    <>
      {n}
      {of != null && <span className="font-normal text-fg-3"> of {of}</span>}
    </>
  );
}

function Fact({
  label,
  children,
  wide,
  span,
  figure,
}: {
  label: string;
  children: ReactNode;
  wide?: boolean;
  span?: number;
  /** A number or date: in the Numbers font. */
  figure?: boolean;
}) {
  const cols = span ?? (wide ? 2 : 1);
  return (
    <div
      className={cn(
        "min-w-0",
        cols === 2 && "col-span-2",
        cols === 3 && "col-span-2 sm:col-span-3",
      )}
    >
      <dt className="column-label mb-0.5 text-fg-3">{label}</dt>
      <dd
        className={cn("m-0 truncate font-medium tabular-nums", figure && "font-mono text-[12.5px]")}
      >
        {children}
      </dd>
    </div>
  );
}
