import { useQuery } from "@tanstack/react-query";
import { ChevronDown, ChevronRight, File as FileIcon, Folder, Magnet, Upload } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import { api, RequestError, unwrap } from "@/api/client";
import type { components } from "@/api/schema";
import { downloadsQuery } from "@/components/shell/Toolbar";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { Card, Skeleton, Spinner, Textarea } from "@/components/ui/misc";
import { Notice } from "@/components/ui/notice";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { errorText } from "@/hooks/torrents";
import { bytes } from "@/lib/format";
import { states } from "@/lib/torrents";
import { cn } from "@/lib/utils";
import { platform } from "@/platform";
import { TagInput } from "./TagInput";

type Preview = components["schemas"]["TorrentPreview"];

/**
 * Add torrents (the design's two Add dialogs, as one): drop or choose
 * .torrent files, or paste magnet links and web addresses, one per line.
 * Each is looked at first (POST /torrents/inspect): a .torrent shows its
 * files at once; a magnet link fetches its details meanwhile, downloading
 * nothing ("Add now" doesn't wait); one Umbra has already offers to add
 * its new trackers. With a single torrent, its files can be left out.
 * Closing the dialog stops waiting on magnet links.
 */
type Item = {
  key: string;
  label: string;
  input: { torrentFile: string } | { magnet: string } | { url: string };
  state: "checking" | "waiting" | "ready" | "error" | "added";
  preview?: Preview;
  error?: string;
};

const noneCategory = "__none__";

async function fileToBase64(f: File): Promise<string> {
  const buf = new Uint8Array(await f.arrayBuffer());
  let s = "";
  for (let i = 0; i < buf.length; i += 0x8000)
    s += String.fromCharCode(...buf.subarray(i, i + 0x8000));
  return btoa(s);
}

/** What a line of the text box is: a magnet link, a web address, or nothing. */
function lineInput(line: string): Item["input"] | undefined {
  const l = line.trim();
  if (l.startsWith("magnet:?")) return { magnet: l };
  if (/^https?:\/\/\S+$/i.test(l)) return { url: l };
  return undefined;
}

export function AddDialog({
  initialText = "",
  initialFiles = [],
  freeSpace,
  knownTags,
  onClose,
  onCreate,
}: {
  initialText?: string;
  initialFiles?: File[];
  freeSpace?: number;
  knownTags: string[];
  onClose: () => void;
  /** Opens Create torrent instead (M8). */
  onCreate?: () => void;
}) {
  const [text, setText] = useState(initialText);
  const [items, setItems] = useState<Item[]>([]);
  const [category, setCategory] = useState(noneCategory);
  const [tags, setTags] = useState<string[]>([]);
  const [paused, setPaused] = useState(false);
  const [skip, setSkip] = useState<Set<number>>(new Set());
  const [adding, setAdding] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);
  const { data: downloads } = useQuery(downloadsQuery);

  const update = (key: string, change: Partial<Item>) =>
    setItems((list) => list.map((it) => (it.key === key ? { ...it, ...change } : it)));

  const inspect = async (it: Item) => {
    try {
      const body = { ...it.input, ...("torrentFile" in it.input ? {} : { fetchDetails: true }) };
      const p = await unwrap(api.POST("/torrents/inspect", { body }));
      update(it.key, {
        preview: p,
        label: p.name,
        state: p.waiting && !p.detailsKnown ? "waiting" : "ready",
      });
    } catch (err) {
      const fields = err instanceof RequestError ? Object.values(err.fields) : [];
      update(it.key, { state: "error", error: fields[0] ?? errorText(err) });
    }
  };
  // The items as they are now, for checking what's new without waiting
  // for a render.
  const known = useRef(new Set<string>());
  const addItems = (candidates: Item[]) => {
    const fresh = candidates.filter((c) => !known.current.has(c.key));
    if (fresh.length === 0) return;
    for (const f of fresh) known.current.add(f.key);
    setItems((list) => [...list, ...fresh]);
    for (const it of fresh) void inspect(it);
  };

  const addFiles = async (files: File[]) => {
    const fresh: Item[] = [];
    for (const f of files) {
      if (!f.name.toLowerCase().endsWith(".torrent")) {
        toast.error(`${f.name} isn't a .torrent file.`);
        continue;
      }
      fresh.push({
        key: `file:${f.name}:${f.size}`,
        label: f.name,
        input: { torrentFile: await fileToBase64(f) },
        state: "checking",
      });
    }
    addItems(fresh);
  };

  // The text box's lines, looked at a moment after typing stops; lines
  // taken out take their item (and a magnet's wait) with them.
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs on the text only
  useEffect(() => {
    const t = setTimeout(() => {
      const lines = text
        .split("\n")
        .map((l) => l.trim())
        .filter(Boolean);
      const keys = new Set(lines.map((l) => `line:${l}`));
      for (const k of [...known.current]) {
        if (k.startsWith("line:") && !keys.has(k)) known.current.delete(k);
      }
      setItems((list) => {
        for (const it of list)
          if (it.key.startsWith("line:") && !keys.has(it.key)) void stopWaiting(it);
        return list.filter((it) => !it.key.startsWith("line:") || keys.has(it.key));
      });
      const fresh: Item[] = [];
      for (const l of lines) {
        const input = lineInput(l);
        if (input) fresh.push({ key: `line:${l}`, label: l, input, state: "checking" });
      }
      addItems(fresh);
    }, 350);
    return () => clearTimeout(t);
  }, [text]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: once, for the files dropped to open the dialog
  useEffect(() => {
    if (initialFiles.length) void addFiles(initialFiles);
  }, []);

  // Magnets waiting for their details: asked every second until they come.
  const waiting = items.filter((it) => it.state === "waiting" && it.preview);
  const waitingKeys = waiting.map((w) => w.key).join("|");
  // biome-ignore lint/correctness/useExhaustiveDependencies: re-armed when the set of waiting magnets changes
  useEffect(() => {
    if (waiting.length === 0) return;
    const t = setInterval(async () => {
      for (const it of waiting) {
        const hash = it.preview?.hash;
        if (!hash) continue;
        try {
          const p = await unwrap(
            api.GET("/torrents/inspect/{hash}", { params: { path: { hash } } }),
          );
          update(it.key, {
            preview: { ...it.preview, ...p },
            label: p.name,
            state: p.detailsKnown ? "ready" : "waiting",
          });
        } catch {
          // Forgotten meanwhile (an hour passed, or Umbra restarted).
          update(it.key, {
            state: "error",
            error: "Umbra stopped waiting for this magnet link's details. Paste it again.",
          });
        }
      }
    }, 1000);
    return () => clearInterval(t);
  }, [waitingKeys]);

  const stopWaiting = async (it: Item) => {
    const hash = it.preview?.hash;
    if (hash && it.preview?.waiting && it.state !== "added") {
      await api.DELETE("/torrents/inspect/{hash}", { params: { path: { hash } } });
    }
  };
  const close = () => {
    for (const it of items) void stopWaiting(it);
    onClose();
  };

  const fresh = items.filter((it) => it.preview && !it.preview.existing && it.state !== "added");
  const existing = items.filter((it) => it.preview?.existing);
  const single =
    fresh.length === 1 && items.filter((i) => i.state !== "error").length === 1
      ? fresh[0]
      : undefined;
  const files = single?.preview?.files;

  const addOne = async (it: Item) => {
    const p = it.preview;
    const input =
      "torrentFile" in it.input
        ? { torrentFile: it.input.torrentFile }
        : p?.torrentFile
          ? { torrentFile: p.torrentFile }
          : { magnet: p?.magnet ?? ("magnet" in it.input ? it.input.magnet : "") };
    const choose = it === single && files && skip.size > 0;
    await unwrap(
      api.POST("/torrents", {
        body: {
          ...input,
          ...(category !== noneCategory ? { category } : {}),
          tags,
          paused,
          ...(choose && files
            ? { filePriorities: files.map((_, i) => (skip.has(i) ? "skip" : "normal")) }
            : {}),
        },
      }),
    );
    update(it.key, { state: "added" });
  };
  const addAll = async () => {
    setAdding(true);
    let ok = 0;
    for (const it of fresh) {
      try {
        await addOne(it);
        ok++;
      } catch (err) {
        toast.error(`${it.label}: ${errorText(err)}`);
      }
    }
    setAdding(false);
    if (ok > 0) {
      toast.success(ok === 1 ? `Added ${fresh[0]?.label}` : `Added ${ok} torrents`);
      onClose();
    }
  };

  const folder = (() => {
    const c = downloads?.categories.find((x) => x.name === category);
    return c?.folder || downloads?.folder || downloads?.defaultFolder;
  })();

  return (
    <Dialog open onOpenChange={(o) => !o && close()}>
      <DialogContent width={760}>
        <DialogHeader
          title="Add torrents"
          description={
            files
              ? "Choose which files to download."
              : "Drop .torrent files, paste magnet links, or choose files."
          }
        />
        <div className="flex min-h-0 flex-col gap-3.5 overflow-auto px-5 pt-1 pb-4">
          <div className="flex flex-col gap-3 sm:flex-row sm:items-stretch">
            <button
              type="button"
              onClick={() => fileInput.current?.click()}
              onDragOver={(e) => e.preventDefault()}
              onDrop={(e) => {
                e.preventDefault();
                void addFiles([...e.dataTransfer.files]);
              }}
              className="flex h-28 flex-none cursor-pointer flex-col items-center justify-center gap-2.5 rounded-md border-[1.5px] border-dashed border-border-2 bg-panel-2 text-center text-fg-2 sm:w-[210px]"
            >
              <Upload className="size-5" aria-hidden="true" />
              <span className="leading-normal">
                <b className="text-fg">Drop .torrent files</b>
                <br />
                or <span className="font-[550] text-accent-text">choose files</span>
              </span>
            </button>
            <input
              ref={fileInput}
              type="file"
              accept=".torrent,application/x-bittorrent"
              multiple
              hidden
              onChange={(e) => {
                void addFiles([...(e.target.files ?? [])]);
                e.target.value = "";
              }}
            />
            <div className="min-w-0 flex-1">
              <label htmlFor="add-links" className="mb-1.5 block text-xs font-semibold text-fg-2">
                Magnet links or URLs <span className="font-normal text-fg-3">· one per line</span>
              </label>
              <Textarea
                id="add-links"
                value={text}
                onChange={(e) => setText(e.target.value)}
                className="h-28 font-mono text-[11.5px]"
                spellCheck={false}
                autoFocus={!initialFiles.length}
              />
            </div>
          </div>

          {items.length > 0 && (
            <Card className="overflow-hidden">
              {items.map((it, i) => (
                <ItemRow
                  key={it.key}
                  item={it}
                  first={i === 0}
                  onAddNow={async () => {
                    try {
                      await addOne(it);
                      toast.success(`Added ${it.label}`);
                    } catch (err) {
                      toast.error(errorText(err));
                    }
                  }}
                  onRemove={() => {
                    void stopWaiting(it);
                    setItems((list) => list.filter((x) => x.key !== it.key));
                    known.current.delete(it.key);
                    if (it.key.startsWith("line:")) {
                      setText((t) =>
                        t
                          .split("\n")
                          .filter((l) => `line:${l.trim()}` !== it.key)
                          .join("\n"),
                      );
                    }
                  }}
                />
              ))}
              {files && single && <FileChooser files={files} skip={skip} onSkip={setSkip} />}
            </Card>
          )}

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-[1.25fr_1fr]">
            <div>
              <label
                htmlFor="add-category"
                className="mb-1.5 block text-xs font-semibold text-fg-2"
              >
                Category
              </label>
              <Select value={category} onValueChange={setCategory}>
                <SelectTrigger id="add-category">
                  <span className="flex min-w-0 items-center gap-2">
                    <Folder className="size-3.5 flex-none text-fg-3" aria-hidden="true" />
                    <SelectValue />
                  </span>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={noneCategory}>No category</SelectItem>
                  {(downloads?.categories ?? []).map((c) => (
                    <SelectItem key={c.name} value={c.name}>
                      {c.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              {folder && (
                <p className="mt-[5px] mb-0 text-xs text-fg-3">
                  Saves to <span className="font-mono break-all">{folder}</span>
                  {freeSpace != null && freeSpace >= 0 ? ` · ${bytes(freeSpace)} free` : ""}
                </p>
              )}
            </div>
            <div>
              <label htmlFor="add-tags" className="mb-1.5 block text-xs font-semibold text-fg-2">
                Tags
              </label>
              <TagInput id="add-tags" value={tags} onChange={setTags} known={knownTags} />
            </div>
          </div>
          <span className="flex items-center gap-2.5">
            <Checkbox
              id="add-paused"
              checked={paused}
              onCheckedChange={(v) => setPaused(v === true)}
            />
            <label htmlFor="add-paused">
              Start paused{" "}
              <span className="text-[12.5px] text-fg-3">
                · add it, but don’t start downloading yet
              </span>
            </label>
          </span>
          <MagnetHandlerOffer />
        </div>
        <DialogFooter>
          {onCreate && items.length === 0 && (
            <button
              type="button"
              onClick={onCreate}
              className="cursor-pointer border-0 bg-transparent p-0 text-[12.5px] font-[550] text-accent-text"
            >
              Create a torrent…
            </button>
          )}
          <span className="text-[12.5px] text-fg-3">
            {[
              fresh.length && `${fresh.length} new`,
              existing.length && `${existing.length} already added`,
            ]
              .filter(Boolean)
              .join(" · ")}
          </span>
          <span className="flex-1" />
          <Button onClick={close}>Cancel</Button>
          <Button
            variant="primary"
            disabled={fresh.length === 0 || adding}
            onClick={() => void addAll()}
          >
            {fresh.some((it) => it.state === "waiting")
              ? "Add now"
              : fresh.length > 1
                ? `Add ${fresh.length} torrents`
                : "Add torrent"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ItemRow({
  item,
  first,
  onAddNow,
  onRemove,
}: {
  item: Item;
  first: boolean;
  onAddNow: () => void;
  onRemove: () => void;
}) {
  const p = item.preview;
  const wrap = cn("flex items-start gap-3 px-3.5 py-3", !first && "border-t border-border");
  if (item.state === "checking") {
    return (
      <div className={wrap}>
        <Spinner className="mt-[3px]" />
        <div className="min-w-0 flex-1 truncate text-fg-2">{item.label}</div>
      </div>
    );
  }
  if (item.state === "error") {
    return (
      <div className={wrap}>
        <Notice tone="bad" className="w-full">
          <span className="min-w-0 flex-1">
            <b className="break-all">{item.label}</b>: {item.error}
          </span>
          <Button className="flex-none" onClick={onRemove}>
            Remove
          </Button>
        </Notice>
      </div>
    );
  }
  if (p?.existing) return <Duplicate item={item} first={first} />;
  if (item.state === "waiting") {
    return (
      <div className={wrap}>
        <Spinner className="mt-[3px]" />
        <div className="min-w-0 flex-1">
          <div className="truncate font-semibold">{item.label}</div>
          <div className="mt-0.5 text-[12.5px] text-fg-2">
            Fetching details… connected to {p?.peers ?? 0} peers. The file list appears here as soon
            as it arrives.
          </div>
          <div className="mt-[11px] flex flex-col gap-[7px]">
            <Skeleton className="w-[62%]" />
            <Skeleton className="w-[48%]" />
            <Skeleton className="w-[55%]" />
          </div>
        </div>
        <Button onClick={onAddNow}>Add now</Button>
      </div>
    );
  }
  const Icon = "magnet" in item.input ? Magnet : FileIcon;
  return (
    <div className={cn(wrap, "items-center py-2.5")}>
      <Icon className="size-5 flex-none text-accent-text" aria-hidden="true" />
      <div className="min-w-0 flex-1">
        <div className="truncate font-semibold">{item.label}</div>
        <div className="text-[12.5px] text-fg-3">
          {item.state === "added"
            ? "Added"
            : [
                p?.size != null && bytes(p.size),
                p?.files &&
                  `${p.files.length.toLocaleString()} ${p.files.length === 1 ? "file" : "files"}`,
                p && `${p.trackers.length} ${p.trackers.length === 1 ? "tracker" : "trackers"}`,
                p?.private && "private",
              ]
                .filter(Boolean)
                .join(" · ")}
        </div>
      </div>
      {item.state !== "added" && (
        <Button variant="ghost" onClick={onRemove}>
          Remove
        </Button>
      )}
    </div>
  );
}

function Duplicate({ item, first }: { item: Item; first: boolean }) {
  const ex = item.preview?.existing;
  const [done, setDone] = useState(false);
  if (!ex) return null;
  const n = ex.newTrackers.length;
  const add = async () => {
    try {
      await unwrap(
        api.POST("/torrents/{hash}/trackers", {
          params: { path: { hash: ex.hash } },
          body: { urls: ex.newTrackers },
        }),
      );
      setDone(true);
      toast.success(`Added ${n === 1 ? "1 tracker" : `${n} trackers`} to ${ex.name}`);
    } catch (err) {
      toast.error(errorText(err));
    }
  };
  return (
    <div className={cn("px-3.5 py-3", !first && "border-t border-border")}>
      <Notice tone="warn">
        <span className="min-w-0 flex-1">
          <b>Already added.</b> {ex.name} is already in your list (
          {states[ex.state].label.toLowerCase()}).
          {n > 0 &&
            !done &&
            ` It has ${n === 1 ? "1 tracker" : `${n} trackers`} that the existing torrent doesn’t.`}
        </span>
        {n > 0 && !done && (
          <Button className="flex-none" onClick={() => void add()}>
            Add the new trackers to it
          </Button>
        )}
      </Notice>
    </div>
  );
}

// ---- choosing files

type Node = {
  name: string;
  path: string;
  depth: number;
  index?: number;
  size: number;
  children: Node[];
};

function tree(files: { path: string; size: number }[]): Node[] {
  const root: Node = { name: "", path: "", depth: -1, size: 0, children: [] };
  files.forEach((f, index) => {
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
          size: 0,
          children: [],
          index: i === parts.length - 1 ? index : undefined,
        };
        at.children.push(next);
      }
      next.size += f.size;
      at = next;
    });
  });
  return root.children;
}

function indexes(n: Node): number[] {
  return n.index != null ? [n.index] : n.children.flatMap(indexes);
}

function FileChooser({
  files,
  skip,
  onSkip,
}: {
  files: { path: string; size: number }[];
  skip: Set<number>;
  onSkip: (s: Set<number>) => void;
}) {
  const nodes = useMemo(() => tree(files), [files]);
  const [closed, setClosed] = useState<Set<string>>(new Set());
  const total = files.reduce((s, f) => s + f.size, 0);
  const chosen = files.reduce((s, f, i) => (skip.has(i) ? s : s + f.size), 0);
  const rows: Node[] = [];
  const walk = (ns: Node[]) => {
    for (const n of ns) {
      rows.push(n);
      if (n.index == null && !closed.has(n.path)) walk(n.children);
    }
  };
  walk(nodes);
  const set = (n: Node, on: boolean) => {
    const next = new Set(skip);
    for (const i of indexes(n)) {
      if (on) next.delete(i);
      else next.add(i);
    }
    onSkip(next);
  };
  return (
    <div className="border-t border-border">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border px-3 py-2">
        <span className="font-semibold">Files</span>
        <span className="flex items-center gap-3.5">
          <span className="tabular-nums">
            <b>{bytes(chosen)}</b> <span className="text-fg-2">of {bytes(total)} selected</span>
          </span>
          <Button variant="ghost" className="h-[26px]" onClick={() => onSkip(new Set())}>
            Select all
          </Button>
          <Button
            variant="ghost"
            className="h-[26px]"
            onClick={() => onSkip(new Set(files.map((_, i) => i)))}
          >
            None
          </Button>
        </span>
      </div>
      <div className="max-h-[280px] overflow-auto px-1">
        {rows.map((n) => {
          const idx = indexes(n);
          const on = idx.filter((i) => !skip.has(i)).length;
          const checked = on === idx.length ? true : on === 0 ? false : "indeterminate";
          const isDir = n.index == null;
          const isOpen = !closed.has(n.path);
          return (
            <div
              key={n.path}
              className={cn(
                "grid h-[31px] grid-cols-[36px_minmax(0,1fr)_100px] items-center border-b border-border text-[12.5px] last:border-b-0",
                checked === false && "opacity-60",
              )}
            >
              <span className="pl-3">
                <Checkbox
                  aria-label={`Download ${n.name}`}
                  checked={checked}
                  onCheckedChange={(v) => set(n, v === true)}
                />
              </span>
              <span
                className="flex min-w-0 items-center gap-1.5"
                style={{ paddingLeft: 8 + n.depth * 20 }}
              >
                {isDir ? (
                  <button
                    type="button"
                    aria-label={isOpen ? `Close ${n.name}` : `Open ${n.name}`}
                    aria-expanded={isOpen}
                    onClick={() =>
                      setClosed((c) => {
                        const next = new Set(c);
                        if (next.has(n.path)) next.delete(n.path);
                        else next.add(n.path);
                        return next;
                      })
                    }
                    className="flex cursor-pointer items-center gap-1 border-0 bg-transparent p-0 text-fg-3"
                  >
                    {isOpen ? (
                      <ChevronDown className="size-3.5" aria-hidden="true" />
                    ) : (
                      <ChevronRight className="size-3.5" aria-hidden="true" />
                    )}
                    <Folder className="size-3.5" aria-hidden="true" />
                  </button>
                ) : (
                  <FileIcon className="ml-[18px] size-3.5 flex-none text-fg-3" aria-hidden="true" />
                )}
                <span className={cn("truncate", isDir && "font-semibold")} title={n.path}>
                  {n.name}
                </span>
              </span>
              <span className="pr-3 text-right text-fg-2 tabular-nums">{bytes(n.size)}</span>
            </div>
          );
        })}
      </div>
    </div>
  );
}

/**
 * "Open magnet links with Umbra": the browser hands magnet links clicked
 * on other sites to this page (?add=…), which opens this dialog with it.
 * Browsers allow it only over https (or on localhost).
 */
function MagnetHandlerOffer() {
  const key = "umbra.magnetHandler";
  const [done, setDone] = useState(() => {
    try {
      return localStorage.getItem(key) === "yes";
    } catch {
      return false;
    }
  });
  if (
    done ||
    !platform().browserOffers ||
    !("registerProtocolHandler" in navigator) ||
    !window.isSecureContext
  )
    return null;
  return (
    <button
      type="button"
      className="self-start border-0 bg-transparent p-0 text-[12.5px] font-[550] text-accent-text hover:underline"
      onClick={() => {
        const here = `${window.location.origin}${window.location.pathname}`;
        try {
          navigator.registerProtocolHandler("magnet", `${here}?add=%s`);
          localStorage.setItem(key, "yes");
          setDone(true);
          toast.success("Your browser will ask to open magnet links with Umbra");
        } catch {
          toast.error("This browser didn't allow it.");
        }
      }}
    >
      Open magnet links with Umbra
    </button>
  );
}
