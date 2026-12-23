import { useQuery } from "@tanstack/react-query";
import {
  ChevronDown,
  ChevronRight,
  CircleAlert,
  CircleCheck,
  Clock,
  Download,
  File,
  Folder,
  FolderOpen,
  Lock,
  LockOpen,
  Pencil,
  Plus,
  RefreshCw,
  Trash2,
} from "lucide-react";
import { type ReactNode, useMemo, useState } from "react";
import { toast } from "sonner";
import type { components } from "@/api/schema";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Textarea } from "@/components/ui/misc";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { ProgressBar } from "@/components/ui/progress";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { download, fileDataHref, useFileDownloads } from "@/hooks/download";
import { showInFolder } from "@/hooks/files";
import {
  errorText,
  type FilePriority,
  peersQuery,
  useEditTrackers,
  useSetFilePriorities,
  useTorrentAction,
} from "@/hooks/torrents";
import { bytes, dash, eta, percent, speed } from "@/lib/format";
import type { Torrent } from "@/lib/torrents";
import { cn } from "@/lib/utils";
import { platform } from "@/platform";

type TrackerList = components["schemas"]["TrackerList"];
type TorrentFile = components["schemas"]["TorrentFile"];

/** A small table (umbra.css .mini-tr): header and rows on one grid. */
function MiniTable({
  cols,
  head,
  children,
}: {
  cols: string;
  head: ReactNode[];
  children: ReactNode;
}) {
  return (
    <div role="table" className="min-w-max" style={{ ["--cols" as string]: cols }}>
      <div
        role="row"
        className="column-label sticky top-0 grid h-[26px] items-center border-b border-border bg-panel font-semibold text-fg-3 [grid-template-columns:var(--cols)]"
      >
        {head.map((h, i) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: fixed headers
          <div key={i} role="columnheader" className="truncate px-2 first:pl-0">
            {h}
          </div>
        ))}
      </div>
      {children}
    </div>
  );
}

function MiniRow({ children, className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      role="row"
      className={cn(
        "grid h-[30px] items-center border-b border-border text-[12.5px] [grid-template-columns:var(--cols)]",
        className,
      )}
      {...props}
    >
      {children}
    </div>
  );
}

function Cell({
  children,
  className,
  right,
}: {
  children: ReactNode;
  className?: string;
  right?: boolean;
}) {
  return (
    <div
      role="cell"
      className={cn(
        "min-w-0 truncate px-2 first:pl-0",
        right && "text-right font-mono text-xs tabular-nums",
        className,
      )}
    >
      {children}
    </div>
  );
}

// ---- Trackers

const trackerStatus = {
  working: { label: "Working", icon: CircleCheck, cls: "text-info" },
  notContacted: { label: "Not contacted yet", icon: Clock, cls: "text-fg-2" },
  error: { label: "Error", icon: CircleAlert, cls: "text-bad" },
} as const;

/**
 * The Trackers tab. `compact` is the phone's: cards instead of a table,
 * the same buttons (Edit and Remove once a card is tapped).
 */
export function TrackersTab({
  t,
  list,
  compact,
}: {
  t: Torrent;
  list?: TrackerList;
  compact?: boolean;
}) {
  const [chosen, setChosen] = useState<string>();
  const act = useTorrentAction();
  const edit = useEditTrackers(t.hash);
  const trackers = list?.trackers ?? [];
  const tiers = () => {
    const by = new Map<number, string[]>();
    for (const tr of trackers) by.set(tr.tier, [...(by.get(tr.tier) ?? []), tr.url]);
    return [...by.entries()].sort((a, b) => a[0] - b[0]).map(([, urls]) => urls);
  };
  const replace = (next: string[][], done: string) =>
    edit.replace.mutate(next, {
      onSuccess: () => toast.success(done),
      onError: (err) => toast.error(errorText(err)),
    });
  const selected = trackers.find((tr) => tr.url === chosen);

  return (
    <div>
      <div
        className={cn(
          "flex flex-wrap items-center gap-1.5",
          compact ? "mb-2.5 gap-2 [&_button]:h-10" : "h-9",
        )}
      >
        <Button
          className={cn(compact && "flex-1 justify-center")}
          onClick={() =>
            act.mutate(
              { action: "reannounce", hashes: [t.hash] },
              { onSuccess: () => toast.success("Asked the trackers for peers") },
            )
          }
        >
          <RefreshCw aria-hidden="true" />
          Reannounce
        </Button>
        <TrackerPopover
          trigger={
            <Button>
              <Plus aria-hidden="true" />
              Add
            </Button>
          }
          title="Add trackers"
          help="One address per line. Each goes in a tier of its own, after the others."
          onSave={(text, close) =>
            edit.add.mutate(lines(text), {
              onSuccess: () => {
                toast.success("Trackers added");
                close();
              },
              onError: (err) => toast.error(errorText(err)),
            })
          }
        />
        {(!compact || selected) && (
          <TrackerPopover
            key={chosen}
            initial={chosen}
            disabled={!selected}
            trigger={
              <Button disabled={!selected} title={selected ? undefined : "Select a tracker first"}>
                <Pencil aria-hidden="true" />
                Edit
              </Button>
            }
            title="Edit tracker"
            onSave={(text, close) => {
              const url = lines(text)[0];
              if (!url || !chosen) return;
              replace(
                tiers().map((tier) => tier.map((u) => (u === chosen ? url : u))),
                "Tracker changed",
              );
              setChosen(url);
              close();
            }}
          />
        )}
        {(!compact || selected) && (
          <Button
            variant="dangerGhost"
            disabled={!selected}
            title={selected ? undefined : "Select a tracker first"}
            onClick={() => {
              if (!chosen) return;
              replace(
                tiers().map((tier) => tier.filter((u) => u !== chosen)),
                "Tracker removed",
              );
              setChosen(undefined);
            }}
          >
            <Trash2 aria-hidden="true" />
            Remove
          </Button>
        )}
        <span className={cn("flex-1", compact && "hidden")} />
        {!compact && (list?.dht || list?.pex) && (
          <span className="text-xs text-fg-3">
            Peers also found through DHT and peer exchange (public torrents)
          </span>
        )}
      </div>
      {trackers.length === 0 ? (
        <p className="m-0 py-6 text-center text-fg-3">
          {list ? "This torrent has no trackers." : "Loading…"}
        </p>
      ) : compact ? (
        <div className="flex flex-col gap-2">
          {trackers.map((tr) => {
            const st = trackerStatus[tr.state];
            const isChosen = tr.url === chosen;
            return (
              <button
                key={tr.url}
                type="button"
                aria-pressed={isChosen}
                onClick={() => setChosen(isChosen ? undefined : tr.url)}
                className={cn(
                  "flex cursor-pointer flex-col gap-[5px] rounded-lg border border-border bg-panel px-3.5 py-3 text-left text-fg",
                  isChosen && "border-accent bg-sel",
                )}
              >
                <span className="truncate font-mono text-[11.5px]">{tr.url}</span>
                <span className="flex items-center justify-between gap-2">
                  <span
                    className={cn("inline-flex min-w-0 items-center gap-1.5 font-medium", st.cls)}
                  >
                    <st.icon className="size-3.5 flex-none" aria-hidden="true" />
                    <span className="truncate">
                      {tr.state === "error" && tr.message ? `Error: ${tr.message}` : st.label}
                    </span>
                  </span>
                  <span className="flex-none text-xs text-fg-2 font-mono tabular-nums">
                    {tr.seeds == null && tr.peers == null
                      ? dash
                      : `${count(tr.seeds ?? 0, "seed")} · ${count(tr.peers ?? 0, "peer")}`}
                  </span>
                </span>
              </button>
            );
          })}
        </div>
      ) : (
        <MiniTable
          cols="minmax(260px,1.6fr) minmax(200px,1.2fr) 70px 70px 120px"
          head={[
            "Tracker",
            "Status",
            <span key="s" className="block text-right">
              Seeds
            </span>,
            <span key="p" className="block text-right">
              Peers
            </span>,
            <span key="n" className="block text-right">
              Next announce
            </span>,
          ]}
        >
          {trackers.map((tr) => {
            const st = trackerStatus[tr.state];
            const isChosen = tr.url === chosen;
            return (
              <MiniRow
                key={tr.url}
                aria-selected={isChosen}
                tabIndex={0}
                onClick={() => setChosen(isChosen ? undefined : tr.url)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault();
                    setChosen(isChosen ? undefined : tr.url);
                  }
                }}
                className={cn(
                  "h-8 cursor-pointer outline-none hover:bg-hover focus-visible:bg-hover",
                  isChosen && "bg-sel hover:bg-sel",
                )}
              >
                <Cell className="font-mono text-xs">{tr.url}</Cell>
                <Cell>
                  <span
                    className={cn("inline-flex items-center gap-1.5 font-medium", st.cls)}
                    title={tr.message}
                  >
                    <st.icon className="size-3.5 flex-none" aria-hidden="true" />
                    {tr.state === "error" && tr.message ? `Error: ${tr.message}` : st.label}
                  </span>
                </Cell>
                <Cell right>{tr.seeds ?? dash}</Cell>
                <Cell right>{tr.peers ?? dash}</Cell>
                <Cell right className="text-fg-2">
                  {nextAnnounce(tr.nextAnnounce)}
                </Cell>
              </MiniRow>
            );
          })}
        </MiniTable>
      )}
    </div>
  );
}

/** "1 seed", "3 seeds". */
function count(n: number, word: string): string {
  return `${n.toLocaleString()} ${n === 1 ? word : `${word}s`}`;
}

function nextAnnounce(iso?: string): string {
  if (!iso) return dash;
  const secs = (new Date(iso).getTime() - Date.now()) / 1000;
  return secs <= 0 ? "Now" : eta(secs);
}

function lines(text: string): string[] {
  return text
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);
}

function TrackerPopover({
  trigger,
  title,
  help,
  initial = "",
  disabled,
  onSave,
}: {
  trigger: ReactNode;
  title: string;
  help?: string;
  initial?: string;
  disabled?: boolean;
  onSave: (text: string, close: () => void) => void;
}) {
  const [open, setOpen] = useState(false);
  const [text, setText] = useState(initial);
  return (
    <Popover open={open && !disabled} onOpenChange={setOpen}>
      <PopoverTrigger asChild>{trigger}</PopoverTrigger>
      <PopoverContent align="start" className="w-[min(420px,calc(100vw-24px))]">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            onSave(text, () => setOpen(false));
          }}
          className="flex flex-col gap-2"
        >
          <label htmlFor={`tr-${title}`} className="text-xs font-semibold text-fg-2">
            {title}
          </label>
          <Textarea
            id={`tr-${title}`}
            rows={3}
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder="udp://tracker.example.org:1337/announce"
            className="font-mono text-xs"
          />
          {help && <p className="m-0 text-xs text-fg-3">{help}</p>}
          <div className="flex justify-end gap-2">
            <Button type="button" onClick={() => setOpen(false)}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" disabled={lines(text).length === 0}>
              Save
            </Button>
          </div>
        </form>
      </PopoverContent>
    </Popover>
  );
}

// ---- Peers

/** The Peers tab; `compact` (the phone's) is a two-line list. */
export function PeersTab({
  t,
  active,
  compact,
}: {
  t: Torrent;
  active: boolean;
  compact?: boolean;
}) {
  const { data } = useQuery({ ...peersQuery(t.hash), enabled: active });
  const peers = [...(data?.peers ?? [])].sort(
    (a, b) => b.downSpeed + b.upSpeed - (a.downSpeed + a.upSpeed),
  );
  if (!data) return <p className="m-0 py-6 text-center text-fg-3">Loading…</p>;
  if (peers.length === 0) {
    return (
      <p className="m-0 py-6 text-center text-fg-3">
        {t.state === "paused" || t.state === "queued" || t.state === "waitingForSpace"
          ? "Not connected to any peers while it isn't running."
          : "No peers connected yet."}
      </p>
    );
  }
  if (compact) {
    return (
      <ul className="m-0 list-none p-0">
        {peers.map((p) => (
          <li key={p.address} className="flex flex-col gap-[3px] border-b border-border py-2.5">
            <span className="flex items-center justify-between gap-2">
              <span className="truncate font-mono text-xs">{p.address}</span>
              <span className="flex-none text-[12.5px] text-fg-2 font-mono tabular-nums">
                <span className="text-down">↓</span> {speed(p.downSpeed, "0 B/s")}
                <span className="ml-1.5 text-up">↑</span> {speed(p.upSpeed, "0 B/s")}
              </span>
            </span>
            <span className="flex items-center justify-between gap-2 text-[12.5px]">
              <span className="truncate text-fg-2">
                {p.client || "Unknown client"} · {p.encrypted ? "Encrypted" : "Plain"} ·{" "}
                {p.incoming ? "In" : "Out"}
              </span>
              <span className="flex-none text-fg-3 font-mono tabular-nums">
                {percent(p.progress)} of file
              </span>
            </span>
          </li>
        ))}
      </ul>
    );
  }
  return (
    <MiniTable
      cols="minmax(190px,1.3fr) minmax(150px,1fr) 180px 160px 96px 96px"
      head={[
        "Address",
        "Client",
        "Flags",
        "Their progress",
        <span key="d" className="block text-right">
          Down
        </span>,
        <span key="u" className="block text-right">
          Up
        </span>,
      ]}
    >
      {peers.map((p) => (
        <MiniRow key={p.address}>
          <Cell className="font-mono text-xs">{p.address}</Cell>
          <Cell className="text-fg-2">{p.client || dash}</Cell>
          <Cell className="flex gap-1">
            {p.encrypted ? (
              <Badge tone="ok" title="Connection is encrypted">
                <Lock aria-hidden="true" />
                Encrypted
              </Badge>
            ) : (
              <Badge tone="warn" title="Connection is not encrypted">
                <LockOpen aria-hidden="true" />
                Plain
              </Badge>
            )}
            <Badge>{p.incoming ? "Incoming" : "Outgoing"}</Badge>
          </Cell>
          <Cell>
            <span className="flex items-center gap-2">
              <ProgressBar
                value={p.progress}
                tone={p.progress >= 1 ? "seeding" : "downloading"}
                size="xs"
                label="Their progress"
              />
              <span className="w-[34px] text-right text-xs text-fg-2 font-mono tabular-nums">
                {percent(p.progress)}
              </span>
            </span>
          </Cell>
          <Cell right>{speed(p.downSpeed, "0 B/s")}</Cell>
          <Cell right>{speed(p.upSpeed, "0 B/s")}</Cell>
        </MiniRow>
      ))}
    </MiniTable>
  );
}

// ---- Files

type Node = {
  name: string;
  path: string;
  depth: number;
  file?: TorrentFile;
  children: Node[];
};

/** The files as a folder tree, folders first, by name. */
function tree(files: TorrentFile[]): Node[] {
  const root: Node = { name: "", path: "", depth: -1, children: [] };
  for (const f of files) {
    const parts = f.path.split("/");
    let at = root;
    parts.forEach((part, i) => {
      const path = parts.slice(0, i + 1).join("/");
      let next = at.children.find((c) => c.path === path);
      if (!next) {
        next = {
          name: part,
          path,
          depth: i,
          children: [],
          file: i === parts.length - 1 ? f : undefined,
        };
        at.children.push(next);
      }
      at = next;
    });
  }
  const sort = (n: Node) => {
    n.children.sort((a, b) => Number(!!a.file) - Number(!!b.file) || a.name.localeCompare(b.name));
    n.children.forEach(sort);
  };
  sort(root);
  return root.children;
}

function filesIn(n: Node): TorrentFile[] {
  return n.file ? [n.file] : n.children.flatMap(filesIn);
}

const priorities: { value: FilePriority; label: string }[] = [
  { value: "skip", label: "Skip" },
  { value: "normal", label: "Normal" },
  { value: "high", label: "High" },
];

/**
 * The Files tab: tick to download, priorities, folders that open and
 * close. `compact` (the phone's) has taller rows with the size and
 * priority on the right.
 */
export function FilesTab({
  t,
  files,
  compact,
}: {
  t: Torrent;
  files?: TorrentFile[];
  compact?: boolean;
}) {
  const set = useSetFilePriorities(t.hash);
  const shell = !!platform().shell;
  // Each file's last column: "Save to this computer", or in the app, where
  // the files are here already, "Show in folder".
  const downloads = useFileDownloads() || shell;
  const nodes = useMemo(() => tree(files ?? []), [files]);
  const [closed, setClosed] = useState<Set<string>>(new Set());
  if (!files) return <p className="m-0 py-6 text-center text-fg-3">Loading…</p>;
  if (files.length === 0)
    return (
      <p className="m-0 py-6 text-center text-fg-3">The files are known once its details arrive.</p>
    );

  const setPriority = (n: Node, p: FilePriority) =>
    set.mutate(filesIn(n).map((f) => ({ index: f.index, priority: p })));
  const rows: Node[] = [];
  const walk = (ns: Node[]) => {
    for (const n of ns) {
      rows.push(n);
      if (!n.file && !closed.has(n.path)) walk(n.children);
    }
  };
  walk(nodes);
  const toggle = (n: Node) =>
    setClosed((c) => {
      const next = new Set(c);
      if (next.has(n.path)) next.delete(n.path);
      else next.add(n.path);
      return next;
    });

  if (compact) {
    return (
      <ul className="m-0 list-none p-0">
        {rows.map((n) => {
          const f = summary(n);
          const isOpen = !closed.has(n.path);
          return (
            <li
              key={n.path}
              className={cn(
                "flex min-h-14 items-center gap-3 border-b border-border py-2",
                f.checked === false && "opacity-55",
              )}
            >
              <Checkbox
                aria-label={`Download ${n.name}`}
                checked={f.checked}
                onCheckedChange={(v) => setPriority(n, v === true ? "normal" : "skip")}
                className="size-[22px] rounded-sm"
              />
              <div className="min-w-0 flex-1" style={{ paddingLeft: n.depth * 16 }}>
                <div className="flex min-w-0 items-center gap-1.5">
                  {n.file ? (
                    <File className="size-3.5 flex-none text-fg-3" aria-hidden="true" />
                  ) : (
                    <button
                      type="button"
                      aria-label={isOpen ? `Close ${n.name}` : `Open ${n.name}`}
                      aria-expanded={isOpen}
                      onClick={() => toggle(n)}
                      className="-m-2 flex cursor-pointer items-center gap-1 border-0 bg-transparent p-2 text-fg-3"
                    >
                      {isOpen ? (
                        <ChevronDown className="size-3.5" aria-hidden="true" />
                      ) : (
                        <ChevronRight className="size-3.5" aria-hidden="true" />
                      )}
                      <Folder className="size-3.5" aria-hidden="true" />
                    </button>
                  )}
                  <span
                    className={cn("truncate font-medium", !n.file && "font-[650]")}
                    title={n.path}
                  >
                    {n.name}
                  </span>
                </div>
                <div className="mt-[5px] flex items-center gap-2">
                  <ProgressBar
                    value={f.progress}
                    tone={
                      f.progress >= 1 ? "seeding" : f.checked === false ? "paused" : "downloading"
                    }
                    size="xs"
                    label={`Progress of ${n.name}`}
                  />
                  <span className="w-[34px] text-right text-[11.5px] text-fg-3 font-mono tabular-nums">
                    {percent(f.progress)}
                  </span>
                </div>
              </div>
              {downloads && <FileDownload hash={t.hash} n={n} compact />}
              <div className="flex flex-none flex-col items-end">
                <span className="text-[12.5px] font-mono tabular-nums">{bytes(f.size)}</span>
                <PrioritySelect n={n} value={f.prio} onChange={setPriority} compact />
              </div>
            </li>
          );
        })}
      </ul>
    );
  }

  return (
    <MiniTable
      cols={`28px minmax(280px,1fr) 90px 120px 170px${downloads ? " 44px" : ""}`}
      head={[
        <span key="d" className="sr-only">
          Download
        </span>,
        "Name",
        <span key="s" className="block text-right">
          Size
        </span>,
        "Priority",
        "Progress",
        ...(downloads
          ? [
              <span key="g" className="sr-only">
                {shell ? "Show in folder" : "Save to this computer"}
              </span>,
            ]
          : []),
      ]}
    >
      {rows.map((n) => {
        const { size, checked, prio: prioValue, progress } = summary(n);
        const isOpen = !closed.has(n.path);
        return (
          <MiniRow key={n.path} className={cn("h-8", checked === false && "opacity-55")}>
            <Cell>
              <Checkbox
                aria-label={`Download ${n.name}`}
                checked={checked}
                onCheckedChange={(v) => setPriority(n, v === true ? "normal" : "skip")}
              />
            </Cell>
            <Cell>
              <span
                className="flex min-w-0 items-center gap-1.5"
                style={{ paddingLeft: 8 + n.depth * 20 }}
              >
                {n.file ? (
                  <File className="size-3.5 flex-none text-fg-3" aria-hidden="true" />
                ) : (
                  <button
                    type="button"
                    aria-label={isOpen ? `Close ${n.name}` : `Open ${n.name}`}
                    aria-expanded={isOpen}
                    onClick={() => toggle(n)}
                    className="flex cursor-pointer items-center gap-1 border-0 bg-transparent p-0 text-fg-3"
                  >
                    {isOpen ? (
                      <ChevronDown className="size-3.5" aria-hidden="true" />
                    ) : (
                      <ChevronRight className="size-3.5" aria-hidden="true" />
                    )}
                    <Folder className="size-3.5" aria-hidden="true" />
                  </button>
                )}
                <span className={cn("truncate", !n.file && "font-semibold")} title={n.path}>
                  {n.name}
                </span>
              </span>
            </Cell>
            <Cell right className="text-fg-2">
              {bytes(size)}
            </Cell>
            <Cell>
              <PrioritySelect n={n} value={prioValue} onChange={setPriority} />
            </Cell>
            <Cell>
              <span className="flex items-center gap-2">
                <ProgressBar
                  value={progress}
                  tone={progress >= 1 ? "seeding" : checked === false ? "paused" : "downloading"}
                  size="xs"
                  label={`Progress of ${n.name}`}
                />
                <span className="w-[34px] text-right text-xs text-fg-2 font-mono tabular-nums">
                  {percent(progress)}
                </span>
              </span>
            </Cell>
            {downloads && (
              <Cell className="flex justify-end overflow-visible px-1 text-clip">
                <FileDownload hash={t.hash} n={n} />
              </Cell>
            )}
          </MiniRow>
        );
      })}
    </MiniTable>
  );
}

/**
 * In the app, a file's button to show it in the file manager. In a browser,
 * a complete file's button to save it to this computer (M10); nothing for
 * a folder or a file not all there yet.
 */
function FileDownload({ hash, n, compact }: { hash: string; n: Node; compact?: boolean }) {
  const f = n.file;
  if (f && f.done > 0 && platform().shell)
    return (
      <Button
        variant="ghost"
        size="icon"
        aria-label={`Show ${n.name} in its folder`}
        title="Show in folder"
        onClick={() => void showInFolder(hash, f.index)}
        className="size-7 flex-none"
      >
        <FolderOpen className="size-4" aria-hidden="true" />
      </Button>
    );
  if (!f || f.done < f.size || platform().shell)
    return compact ? <span className="w-11 flex-none" /> : null;
  return (
    <Button
      variant="ghost"
      size="icon"
      aria-label={`Save ${n.name} to this computer`}
      title="Save to this computer"
      onClick={() => void download(fileDataHref(hash, f.index))}
      className={cn("flex-none", compact ? "size-11" : "size-7")}
    >
      <Download className="size-4" aria-hidden="true" />
    </Button>
  );
}

/** A file's or folder's size, progress, ticks and priority, from its files. */
function summary(n: Node) {
  const fs = filesIn(n);
  const size = fs.reduce((s, f) => s + f.size, 0);
  const done = fs.reduce((s, f) => s + f.done, 0);
  const wanted = fs.filter((f) => f.priority !== "skip").length;
  const checked: boolean | "indeterminate" =
    wanted === fs.length ? true : wanted === 0 ? false : "indeterminate";
  const prio = new Set(fs.map((f) => f.priority));
  return {
    size,
    checked,
    prio: prio.size === 1 ? [...prio][0] : undefined,
    progress: size > 0 ? done / size : 0,
  };
}

function PrioritySelect({
  n,
  value,
  onChange,
  compact,
}: {
  n: Node;
  value?: FilePriority;
  onChange: (n: Node, p: FilePriority) => void;
  compact?: boolean;
}) {
  return (
    <Select value={value} onValueChange={(v) => onChange(n, v as FilePriority)}>
      <SelectTrigger
        size="sm"
        className={cn(
          "bg-transparent",
          compact
            ? "-mr-2 h-7 w-auto gap-1 border-transparent text-[11.5px] text-fg-3"
            : "w-[92px]",
        )}
        aria-label={`Priority of ${n.name}`}
      >
        <SelectValue placeholder="Mixed" />
      </SelectTrigger>
      <SelectContent>
        {priorities.map((p) => (
          <SelectItem key={p.value} value={p.value}>
            {p.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
