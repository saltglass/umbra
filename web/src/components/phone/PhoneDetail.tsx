import { useQuery } from "@tanstack/react-query";
import { ChevronLeft, CircleCheck, Ellipsis, Pause, Play, Trash2 } from "lucide-react";
import { type DetailTab, GeneralFacts } from "@/components/detail/DetailPanel";
import { FilesTab, PeersTab, TrackersTab } from "@/components/detail/DetailTabs";
import { MoreMenu } from "@/components/torrents/RowMenu";
import { Button } from "@/components/ui/button";
import { ProgressBar } from "@/components/ui/progress";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useActions } from "@/hooks/actions";
import { filesQuery, trackersQuery, useTorrentAction } from "@/hooks/torrents";
import { bytes, eta, percent, speed } from "@/lib/format";
import { noteOf, states, type Torrent } from "@/lib/torrents";
import { cn } from "@/lib/utils";

/**
 * The phone's torrent screen (the design's Phone artboard, detail): back,
 * the name and ⋯ (the right-click menu's actions); the status, progress
 * and the three everyday buttons; then the same four tabs as the desktop's
 * panel, laid out for a narrow screen.
 */
export function PhoneDetail({
  t,
  tab,
  onTab,
  onBack,
  categories,
  tags,
  onRemove,
  onMove,
  onEditTags,
  onLimits,
}: {
  t: Torrent;
  tab: DetailTab;
  onTab: (t: DetailTab) => void;
  onBack: () => void;
  categories: string[];
  tags: string[];
  onRemove: () => void;
  onMove: () => void;
  onEditTags: () => void;
  onLimits: () => void;
}) {
  const s = states[t.state];
  const actions = useActions();
  const act = useTorrentAction();
  const trackers = useQuery(trackersQuery(t.hash));
  const files = useQuery(filesQuery(t.hash));
  const paused = t.state === "paused" || t.state === "error";
  const missing = t.state === "missingFiles";
  const stopped =
    paused ||
    missing ||
    t.state === "queued" ||
    t.state === "waitingForVpn" ||
    t.state === "waitingForSpace";
  const note = noteOf(t);
  const have = t.size * t.progress;

  return (
    <main className="flex h-full flex-col bg-bg">
      <header className="flex h-[52px] flex-none items-center gap-1 border-b border-border bg-panel pt-[env(safe-area-inset-top)] pr-1 pl-1">
        <Button
          variant="ghost"
          size="icon"
          className="size-11"
          aria-label="Back to list"
          onClick={onBack}
        >
          <ChevronLeft className="!size-5" aria-hidden="true" />
        </Button>
        <h1 className="m-0 min-w-0 flex-1 truncate font-display text-base font-semibold">
          {t.name}
        </h1>
        <MoreMenu
          targets={[t]}
          categories={categories}
          tags={tags}
          onRemove={onRemove}
          onMove={onMove}
          onEditTags={onEditTags}
          onLimits={onLimits}
          trigger={
            <Button variant="ghost" size="icon" className="size-11" aria-label="More actions">
              <Ellipsis className="!size-5" aria-hidden="true" />
            </Button>
          }
        />
      </header>
      <div className="flex-none border-b border-border bg-panel px-4 pt-3.5 pb-3">
        <div className="mb-2 flex items-center justify-between gap-2">
          <span className={cn("inline-flex items-center gap-1.5 font-medium", s.text)}>
            <s.icon className="size-4" aria-hidden="true" />
            {s.label}
          </span>
          {!stopped && (
            <span className="font-mono text-xs text-fg-2 tabular-nums">
              ↓ {speed(t.downSpeed, "0 B/s")} · ↑ {speed(t.upSpeed, "0 B/s")}
            </span>
          )}
        </div>
        <ProgressBar value={t.progress} tone={s.bar} size="big" label="Progress" />
        <div className="mt-[7px] font-mono text-[13px] font-medium tabular-nums">
          {t.state === "fetchingDetails"
            ? "Fetching details…"
            : `${percent(t.progress)} · ${bytes(have)} of ${bytes(t.size)}${t.etaSeconds ? ` · ETA ${eta(t.etaSeconds)}` : ""}`}
        </div>
        {note && <p className={cn("mt-1.5 mb-0 text-[12.5px]", note.tone)}>{note.text}</p>}
        <div className="mt-3 flex gap-2 [&>button]:h-11 [&>button]:flex-1 [&>button]:justify-center">
          {missing ? null : paused ? (
            <Button onClick={() => actions.resume([t])}>
              <Play aria-hidden="true" />
              Resume
            </Button>
          ) : (
            <Button onClick={() => actions.pause([t])}>
              <Pause aria-hidden="true" />
              Pause
            </Button>
          )}
          <Button onClick={() => act.mutate({ action: "recheck", hashes: [t.hash] })}>
            <CircleCheck aria-hidden="true" />
            {missing ? "Download again" : "Recheck"}
          </Button>
          <Button variant="dangerGhost" onClick={onRemove}>
            <Trash2 aria-hidden="true" />
            Remove
          </Button>
        </div>
      </div>
      <Tabs
        value={tab}
        onValueChange={(v) => onTab(v as DetailTab)}
        className="flex min-h-0 flex-1 flex-col"
      >
        <TabsList aria-label="Details" className="h-[46px] bg-panel px-1.5">
          {(
            [
              ["general", "General"],
              ["trackers", "Trackers"],
              ["peers", "Peers"],
              ["files", "Files"],
            ] as const
          ).map(([id, label]) => (
            <TabsTrigger key={id} value={id} className="h-[45px]">
              {label}
            </TabsTrigger>
          ))}
        </TabsList>
        <TabsContent
          value="general"
          className="overflow-auto p-4 pb-[max(16px,env(safe-area-inset-bottom))]"
        >
          <GeneralFacts t={t} />
        </TabsContent>
        <TabsContent value="trackers" className="overflow-auto px-3 pt-3 pb-4">
          <TrackersTab t={t} list={trackers.data} compact />
        </TabsContent>
        <TabsContent value="peers" className="overflow-auto px-4 pt-1">
          <PeersTab t={t} active={tab === "peers"} compact />
        </TabsContent>
        <TabsContent value="files" className="overflow-auto px-3">
          <FilesTab t={t} files={files.data?.files} compact />
        </TabsContent>
      </Tabs>
    </main>
  );
}
