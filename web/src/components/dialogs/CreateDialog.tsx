import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowUp,
  Check,
  ChevronRight,
  Download,
  File as FileIcon,
  Folder,
  FolderUp,
  RotateCw,
  Upload,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, RequestError, unwrap } from "@/api/client";
import { downloadsQuery } from "@/components/shell/Toolbar";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogFooter,
  DialogHeader,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Card, Field, Skeleton, Spinner, Textarea } from "@/components/ui/misc";
import { Notice } from "@/components/ui/notice";
import { ProgressBar } from "@/components/ui/progress";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  busy,
  type PickedFile,
  shownInDialog,
  torrentFileHref,
  uploads,
  useUploads,
} from "@/hooks/creations";
import { feed, useFeed } from "@/hooks/feed";
import { choosePath, saveFrom } from "@/hooks/files";
import { errorText } from "@/hooks/torrents";
import { bytes, count } from "@/lib/format";
import { cn } from "@/lib/utils";
import { platform } from "@/platform";
import { droppedPaths } from "@/platform/shell";
import { TagInput } from "./TagInput";

/**
 * Create torrent (M8, docs/m8-plan.md). Step one chooses what to share: a
 * file or folder on the server (the folder browser), or files from this
 * computer, uploaded to the default download folder or a category's (they
 * stay there: Umbra seeds from them). Step two is the details. Then the
 * dialog follows the work (the upload, then reading every file) and offers
 * the .torrent file; it can be closed meanwhile, and the status bar's note
 * opens it again.
 *
 * In the desktop app everything is on this computer, so there is only one
 * source: a file or folder chosen or dropped is shared by its path, from
 * where it is. A drop without a path (Windows) is copied in, as an upload.
 */
export type CreateTarget = { jobKey?: string; creationId?: string };

const noneCategory = "__none__";
const pieceSizes = [14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26].map((p) => 2 ** p);

export function CreateDialog({
  follow,
  knownTags,
  onClose,
}: {
  /** Opens on the work under way (the status bar's note) instead of a new torrent. */
  follow?: CreateTarget;
  knownTags: string[];
  onClose: () => void;
}) {
  const [target, setTarget] = useState<CreateTarget | undefined>(follow);
  const [step, setStep] = useState<"source" | "details">("source");
  const [source, setSource] = useState<"server" | "upload">("server");
  // The app: "server" is by path, "upload" a drop without one.
  const shell = !!platform().shell;
  const [path, setPath] = useState<string>();
  const [picked, setPicked] = useState<Picked>();
  const [uploadCategory, setUploadCategory] = useState(noneCategory);
  const { data: downloads } = useQuery(downloadsQuery);

  if (target)
    return <Progress target={target} onClose={onClose} onAnother={() => setTarget(undefined)} />;

  const name = source === "server" ? path && nameOf(path) : picked?.files[0]?.path.split("/")[0];
  const ready = source === "server" ? !!path : !!picked && !picked.problem;

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent width={680}>
        <DialogHeader
          title="Create torrent"
          description={
            step === "source"
              ? shell
                ? "Share a file or folder on this computer."
                : "Share a file or folder: one already on the server, or one from this computer."
              : `Details for ${name}`
          }
        />
        {step === "source" ? (
          <>
            {!shell && (
              <Tabs value={source} onValueChange={(v) => setSource(v as typeof source)}>
                <TabsList className="px-5">
                  <TabsTrigger value="server">On the server</TabsTrigger>
                  <TabsTrigger value="upload">From this computer</TabsTrigger>
                </TabsList>
              </Tabs>
            )}
            <DialogBody className="pt-3.5">
              {shell ? (
                <AppPicker
                  path={source === "server" ? path : undefined}
                  onPath={(p) => {
                    setSource("server");
                    setPath(p);
                  }}
                  picked={source === "upload" ? picked : undefined}
                  onPick={(p) => {
                    setSource("upload");
                    setPicked(p);
                  }}
                  start={folderOf(downloads, noneCategory)}
                  folder={folderOf(downloads, uploadCategory)}
                />
              ) : source === "server" ? (
                <FolderBrowser selected={path} onSelect={setPath} />
              ) : (
                <UploadPicker
                  picked={picked}
                  onPick={setPicked}
                  category={uploadCategory}
                  onCategory={setUploadCategory}
                  folder={folderOf(downloads, uploadCategory)}
                  categories={downloads?.categories.map((c) => c.name) ?? []}
                />
              )}
            </DialogBody>
            <DialogFooter>
              <span className="min-w-0 truncate text-[12.5px] text-fg-3">
                {source === "server" && path ? name : null}
                {source === "upload" && picked && !picked.problem
                  ? `${count(picked.files.length)} ${picked.files.length === 1 ? "file" : "files"}, ${bytes(picked.size)}`
                  : null}
              </span>
              <span className="flex-1" />
              <Button onClick={onClose}>Cancel</Button>
              <Button variant="primary" disabled={!ready} onClick={() => setStep("details")}>
                Next
              </Button>
            </DialogFooter>
          </>
        ) : (
          <Details
            source={
              source === "server"
                ? { path: path as string }
                : { picked: picked as Picked, category: uploadCategory }
            }
            defaultCategory={
              source === "upload" ? uploadCategory : (categoryOf(downloads, path) ?? noneCategory)
            }
            categories={downloads?.categories.map((c) => c.name) ?? []}
            knownTags={knownTags}
            onBack={() => setStep("source")}
            onStarted={setTarget}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

/** The last part of a path, on any system (Windows' use backslashes). */
function nameOf(path: string) {
  return path.split(/[\\/]/).filter(Boolean).pop();
}

type Downloads = {
  folder?: string;
  defaultFolder?: string;
  categories: { name: string; folder?: string }[];
};

/** What follows folder in path, if path starts with it. */
function after(path: string, folder: string) {
  return path.startsWith(folder) ? path.slice(folder.length) : undefined;
}

/** The category whose own folder holds path, if one does (the longest match). */
function categoryOf(d: Downloads | undefined, path: string | undefined) {
  if (!path) return undefined;
  const inside = (d?.categories ?? []).filter(
    (c) => c.folder && /^[\\/]/.test(after(path, c.folder.replace(/[\\/]+$/, "")) ?? ""),
  );
  inside.sort((a, b) => (b.folder?.length ?? 0) - (a.folder?.length ?? 0));
  return inside[0]?.name;
}

function folderOf(d: Downloads | undefined, category: string) {
  const c = d?.categories.find((x) => x.name === category);
  return c?.folder || d?.folder || d?.defaultFolder;
}

// ---- on the server

/** The folder browser: the download and category folders, and what's in them. */
function FolderBrowser({
  selected,
  onSelect,
}: {
  selected?: string;
  onSelect: (path: string | undefined) => void;
}) {
  const [at, setAt] = useState("");
  const { data, error, isPending } = useQuery({
    queryKey: ["folders", at],
    queryFn: () => unwrap(api.GET("/folders", { params: { query: at ? { path: at } : {} } })),
  });
  const top = at === "";
  const open = (p: string) => {
    setAt(p);
    onSelect(undefined);
  };
  return (
    <div className="flex flex-col gap-2">
      <div className="flex min-w-0 items-center gap-2">
        <Button
          variant="ghost"
          size="icon"
          aria-label="Up"
          disabled={top}
          onClick={() => open(data?.parent ?? "")}
        >
          <ArrowUp aria-hidden="true" />
        </Button>
        <span className={cn("min-w-0 truncate text-[12.5px] text-fg-2", !top && "font-mono")}>
          {top ? "Folders you can share from" : at}
        </span>
      </div>
      <Card
        className="max-h-[320px] min-h-[160px] overflow-auto"
        role="listbox"
        aria-label="Files and folders"
      >
        {isPending ? (
          <div className="flex flex-col gap-2.5 p-3.5">
            <Skeleton className="w-[55%]" />
            <Skeleton className="w-[40%]" />
            <Skeleton className="w-[48%]" />
          </div>
        ) : error ? (
          <Notice tone="bad" className="m-3">
            {errorText(error)}
          </Notice>
        ) : data.entries.length === 0 ? (
          <p className="m-0 p-4 text-fg-3">
            {top ? "There are no folders to share from yet." : "Nothing to share in this folder."}
          </p>
        ) : (
          data.entries.map((e, i) => {
            const chosen = selected === e.path;
            return (
              <div
                key={e.path}
                role="option"
                aria-selected={chosen}
                tabIndex={0}
                onClick={() => (top ? open(e.path) : onSelect(e.path))}
                onDoubleClick={() => e.folder && open(e.path)}
                onKeyDown={(k) => {
                  if (k.key === "Enter" || k.key === " ") {
                    k.preventDefault();
                    if (top) open(e.path);
                    else onSelect(e.path);
                  }
                  if (k.key === "ArrowRight" && e.folder) open(e.path);
                }}
                className={cn(
                  "flex h-9 cursor-pointer items-center gap-2.5 px-3 outline-none",
                  i > 0 && "border-t border-border",
                  chosen ? "bg-sel" : "hover:bg-hover",
                  "focus-visible:shadow-[inset_0_0_0_2px_var(--focus-ring)]",
                )}
              >
                {e.folder ? (
                  <Folder className="size-4 flex-none text-fg-3" aria-hidden="true" />
                ) : (
                  <FileIcon className="size-4 flex-none text-fg-3" aria-hidden="true" />
                )}
                <span className="min-w-0 flex-1 truncate">{e.name}</span>
                {!e.folder && e.size != null && (
                  <span className="flex-none font-mono text-xs text-fg-3">{bytes(e.size)}</span>
                )}
                {chosen && (
                  <Check className="size-4 flex-none text-accent-text" aria-hidden="true" />
                )}
                {e.folder && !top && (
                  <Button
                    variant="ghost"
                    className="h-7 flex-none px-2"
                    onClick={(ev) => {
                      ev.stopPropagation();
                      open(e.path);
                    }}
                  >
                    Open
                    <ChevronRight aria-hidden="true" />
                  </Button>
                )}
                {e.folder && top && (
                  <ChevronRight className="size-4 flex-none text-fg-3" aria-hidden="true" />
                )}
              </div>
            );
          })
        )}
      </Card>
      <p className="m-0 text-xs text-fg-3">
        {top
          ? "Open a folder, then choose the file or folder to share."
          : "Choose one file or folder. Hidden files are left out of the torrent."}
      </p>
    </div>
  );
}

// ---- from this computer

type Picked = {
  files: PickedFile[];
  size: number;
  /** Hidden files left out (.DS_Store and the like). */
  hidden: number;
  /** Why these can't be uploaded, in words. */
  problem?: string;
};

function hiddenPath(p: string) {
  return p.split("/").some((part) => part.startsWith("."));
}

/** What was chosen: one file, or everything in one folder. */
export function pick(files: PickedFile[]): Picked {
  const kept = files.filter((f) => !hiddenPath(f.path));
  const picked: Picked = {
    files: kept.sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0)),
    size: kept.reduce((n, f) => n + f.file.size, 0),
    hidden: files.length - kept.length,
  };
  const roots = new Set(kept.map((f) => f.path.split("/")[0]));
  if (kept.length === 0)
    picked.problem = "There's nothing to share here (hidden files are left out).";
  else if (roots.size > 1 || (kept.length > 1 && !kept[0]?.path.includes("/")))
    picked.problem = "Choose one file, or one folder with everything in it.";
  else if (picked.size === 0) picked.problem = "Every file is empty: there's nothing to share.";
  return picked;
}

/** Everything inside a dropped folder, with paths starting at its name. */
async function walk(entry: FileSystemEntry, prefix = ""): Promise<PickedFile[]> {
  const path = prefix ? `${prefix}/${entry.name}` : entry.name;
  if (entry.isFile) {
    const file = await new Promise<File>((ok, fail) =>
      (entry as FileSystemFileEntry).file(ok, fail),
    );
    return [{ path, file }];
  }
  const reader = (entry as FileSystemDirectoryEntry).createReader();
  const out: PickedFile[] = [];
  // readEntries gives a batch at a time, until an empty one.
  for (;;) {
    const batch = await new Promise<FileSystemEntry[]>((ok, fail) => reader.readEntries(ok, fail));
    if (batch.length === 0) break;
    for (const e of batch) out.push(...(await walk(e, path)));
  }
  return out;
}

/** Everything dropped. Called during the drop: the list is gone after it. */
async function dropped(e: React.DragEvent): Promise<PickedFile[]> {
  const entries = [...e.dataTransfer.items]
    .map((it) => it.webkitGetAsEntry?.())
    .filter((x): x is FileSystemEntry => !!x);
  const files: PickedFile[] = [];
  for (const en of entries) files.push(...(await walk(en)));
  return files;
}

/** The desktop app's one source: something on this computer, by its path. */
function AppPicker({
  path,
  onPath,
  picked,
  onPick,
  start,
  folder,
}: {
  path?: string;
  onPath: (p: string) => void;
  picked?: Picked;
  onPick: (p: Picked) => void;
  /** Where the system's window opens. */
  start?: string;
  /** Where a drop without a path is copied to. */
  folder?: string;
}) {
  const [problem, setProblem] = useState<string>();
  const [reading, setReading] = useState(false);
  const choose = async (what: "file" | "folder") => {
    const p = await choosePath(what, start);
    if (!p) return;
    setProblem(undefined);
    onPath(p);
  };
  const onDrop = async (e: React.DragEvent) => {
    e.preventDefault();
    setProblem(undefined);
    const [first, ...more] = droppedPaths(e);
    if (more.length > 0) {
      setProblem("Choose one file, or one folder with everything in it.");
      return;
    }
    if (first) {
      onPath(first);
      return;
    }
    const files = dropped(e);
    setReading(true);
    try {
      onPick(pick(await files));
    } finally {
      setReading(false);
    }
  };
  const wrong = problem ?? picked?.problem;
  const name = path ? nameOf(path) : picked?.files[0]?.path.split("/")[0];
  return (
    <div className="flex flex-col gap-3.5">
      <fieldset
        aria-label="Drop a file or a folder"
        data-takes-paths=""
        onDragOver={(e) => e.preventDefault()}
        onDrop={(e) => void onDrop(e)}
        className="m-0 flex min-w-0 flex-col items-center justify-center gap-3 rounded-md border-[1.5px] border-dashed border-border-2 bg-panel-2 px-4 py-6 text-center text-fg-2"
      >
        {reading ? (
          <Spinner label="Reading the folder" />
        ) : (
          <Upload className="size-5" aria-hidden="true" />
        )}
        <span>
          <b className="text-fg">Drop a file or a folder here</b>
          <br />
          or choose one:
        </span>
        <span className="flex flex-wrap justify-center gap-2">
          <Button onClick={() => void choose("file")}>
            <FileIcon aria-hidden="true" />A file
          </Button>
          <Button onClick={() => void choose("folder")}>
            <FolderUp aria-hidden="true" />A folder
          </Button>
        </span>
      </fieldset>
      {wrong ? (
        <Notice tone="bad">{wrong}</Notice>
      ) : (
        name && (
          <Card className="px-3.5 py-3">
            <span className="block truncate font-semibold">{name}</span>
            <span className="block text-[12.5px] break-all text-fg-2">
              {path ?? `It will be copied into ${folder ?? "the download folder"}.`}
            </span>
          </Card>
        )
      )}
      <p className="m-0 text-xs text-fg-3">
        {path || !picked
          ? "Umbra seeds it from where it is: don't move or change it afterwards. Hidden files are left out."
          : "To share it from where it is, without copying, use the buttons instead."}
      </p>
    </div>
  );
}

function UploadPicker({
  picked,
  onPick,
  category,
  onCategory,
  folder,
  categories,
}: {
  picked?: Picked;
  onPick: (p: Picked) => void;
  category: string;
  onCategory: (c: string) => void;
  folder?: string;
  categories: string[];
}) {
  const fileInput = useRef<HTMLInputElement>(null);
  const folderInput = useRef<HTMLInputElement>(null);
  const [reading, setReading] = useState(false);
  const qc = useQueryClient();
  const { data: unfinished } = useQuery({
    queryKey: ["uploads"],
    queryFn: () => unwrap(api.GET("/uploads")),
  });
  const running = useUploads();
  // Unfinished uploads this page isn't sending: left by a reload, or by
  // another browser.
  const left = (unfinished ?? []).filter((u) => !running.some((j) => j.uploadId === u.id));

  useEffect(() => {
    // webkitdirectory isn't in React's types.
    folderInput.current?.setAttribute("webkitdirectory", "");
  }, []);

  const onDrop = async (e: React.DragEvent) => {
    e.preventDefault();
    const files = dropped(e);
    setReading(true);
    try {
      onPick(pick(await files));
    } finally {
      setReading(false);
    }
  };

  return (
    <div className="flex flex-col gap-3.5">
      {left.map((u) => (
        <Notice key={u.id}>
          <span className="min-w-0 flex-1">
            An upload of <b className="break-all">{u.name}</b> stopped at{" "}
            {u.size ? Math.floor((u.received / u.size) * 100) : 0}%. Choose the same{" "}
            {u.files.length === 1 ? "file" : "folder"} again to carry on from there.
          </span>
          <Button
            className="flex-none"
            onClick={async () => {
              await api.DELETE("/uploads/{id}", { params: { path: { id: u.id } } });
              void qc.invalidateQueries({ queryKey: ["uploads"] });
            }}
          >
            Discard
          </Button>
        </Notice>
      ))}
      <fieldset
        aria-label="Drop a file or a folder"
        onDragOver={(e) => e.preventDefault()}
        onDrop={(e) => void onDrop(e)}
        className="m-0 flex min-w-0 flex-col items-center justify-center gap-3 rounded-md border-[1.5px] border-dashed border-border-2 bg-panel-2 px-4 py-6 text-center text-fg-2"
      >
        {reading ? (
          <Spinner label="Reading the folder" />
        ) : (
          <Upload className="size-5" aria-hidden="true" />
        )}
        <span>
          <b className="text-fg">Drop a file or a folder here</b>
          <br />
          or choose one:
        </span>
        <span className="flex flex-wrap justify-center gap-2">
          <Button onClick={() => fileInput.current?.click()}>
            <FileIcon aria-hidden="true" />A file
          </Button>
          <Button onClick={() => folderInput.current?.click()}>
            <FolderUp aria-hidden="true" />A folder
          </Button>
        </span>
        <input
          ref={fileInput}
          type="file"
          hidden
          onChange={(e) => {
            const f = e.target.files?.[0];
            if (f) onPick(pick([{ path: f.name, file: f }]));
            e.target.value = "";
          }}
        />
        <input
          ref={folderInput}
          type="file"
          multiple
          hidden
          onChange={(e) => {
            const files = [...(e.target.files ?? [])].map((f) => ({
              path: f.webkitRelativePath || f.name,
              file: f,
            }));
            if (files.length) onPick(pick(files));
            e.target.value = "";
          }}
        />
      </fieldset>
      {picked &&
        (picked.problem ? (
          <Notice tone="bad">{picked.problem}</Notice>
        ) : (
          <Card className="flex items-center gap-3 px-3.5 py-3">
            {picked.files[0]?.path.includes("/") ? (
              <Folder className="size-4 flex-none text-fg-3" aria-hidden="true" />
            ) : (
              <FileIcon className="size-4 flex-none text-fg-3" aria-hidden="true" />
            )}
            <span className="min-w-0 flex-1">
              <span className="block truncate font-semibold">
                {picked.files[0]?.path.split("/")[0]}
              </span>
              <span className="block text-[12.5px] text-fg-2">
                {count(picked.files.length)} {picked.files.length === 1 ? "file" : "files"},{" "}
                {bytes(picked.size)}
                {picked.hidden > 0 &&
                  ` · ${count(picked.hidden)} hidden ${picked.hidden === 1 ? "file" : "files"} left out`}
              </span>
            </span>
          </Card>
        ))}
      <Field
        id="create-save-to"
        label="Save to"
        help={
          folder ? (
            <>
              Into <span className="font-mono break-all">{folder}</span>. The files stay there:
              Umbra seeds from them.
            </>
          ) : undefined
        }
      >
        <Select value={category} onValueChange={onCategory}>
          <SelectTrigger id="create-save-to">
            <span className="flex min-w-0 items-center gap-2">
              <Folder className="size-3.5 flex-none text-fg-3" aria-hidden="true" />
              <SelectValue />
            </span>
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={noneCategory}>The download folder</SelectItem>
            {categories.map((c) => (
              <SelectItem key={c} value={c}>
                {c}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </Field>
    </div>
  );
}

// ---- details

/** Tracker tiers from the text box: one address per line, a blank line between tiers. */
export function trackerTiers(text: string): string[][] {
  const tiers: string[][] = [[]];
  for (const raw of text.split("\n")) {
    const line = raw.trim();
    if (!line) {
      if ((tiers.at(-1) ?? []).length) tiers.push([]);
      continue;
    }
    tiers.at(-1)?.push(line);
  }
  return tiers.filter((t) => t.length > 0);
}

/** The first line that isn't a tracker's address, if any. */
export function badTracker(text: string): string | undefined {
  for (const tier of trackerTiers(text)) {
    for (const a of tier) {
      try {
        const u = new URL(a);
        if (!["http:", "https:", "udp:"].includes(u.protocol) || !u.host) return a;
      } catch {
        return a;
      }
    }
  }
  return undefined;
}

function Details({
  source,
  defaultCategory,
  categories,
  knownTags,
  onBack,
  onStarted,
}: {
  source: { path: string } | { picked: Picked; category: string };
  defaultCategory: string;
  categories: string[];
  knownTags: string[];
  onBack: () => void;
  onStarted: (t: CreateTarget) => void;
}) {
  const [trackers, setTrackers] = useState("");
  const [privateChoice, setPrivateChoice] = useState<boolean>();
  const [comment, setComment] = useState("");
  const [sourceTag, setSourceTag] = useState("");
  const [advanced, setAdvanced] = useState(false);
  const [pieceLength, setPieceLength] = useState(0);
  const [seed, setSeed] = useState(true);
  const [category, setCategory] = useState(defaultCategory);
  const [tags, setTags] = useState<string[]>([]);
  const [starting, setStarting] = useState(false);
  const [problems, setProblems] = useState<Record<string, string>>({});

  const tiers = useMemo(() => trackerTiers(trackers), [trackers]);
  // Private by default once there are trackers, until chosen by hand.
  const isPrivate = privateChoice ?? tiers.length > 0;
  const bad = badTracker(trackers);
  const previewBody =
    "path" in source
      ? { path: source.path, pieceLength }
      : { size: source.picked.size, pieceLength };
  const { data: preview, error: previewError } = useQuery({
    queryKey: ["creation-preview", previewBody],
    queryFn: () => unwrap(api.POST("/creations/preview", { body: previewBody })),
  });
  const files = "path" in source ? preview?.files : source.picked.files.length;

  const options = {
    trackers: tiers,
    private: isPrivate,
    ...(comment.trim() ? { comment: comment.trim() } : {}),
    ...(sourceTag.trim() ? { source: sourceTag.trim() } : {}),
    pieceLength,
    seed,
    ...(seed && category !== noneCategory ? { category } : {}),
    ...(seed ? { tags } : {}),
  };

  const start = async () => {
    setStarting(true);
    setProblems({});
    try {
      if ("path" in source) {
        const c = await unwrap(api.POST("/creations", { body: { ...options, path: source.path } }));
        feed.setCreations([...(feed.getState().creations ?? []), c]);
        onStarted({ creationId: c.id });
      } else {
        const cat = source.category === noneCategory ? "" : source.category;
        onStarted({ jobKey: await uploads.start(source.picked.files, cat, options) });
      }
    } catch (err) {
      setProblems(err instanceof RequestError ? err.fields : {});
      if (!(err instanceof RequestError) || Object.keys(err.fields).length === 0)
        setProblems({ "": errorText(err) });
      setStarting(false);
    }
  };

  return (
    <>
      <DialogBody>
        <p className="m-0 text-[13px] text-fg-2" aria-live="polite">
          {previewError ? (
            <span className="text-bad">{errorText(previewError)}</span>
          ) : preview ? (
            <>
              {count(files ?? 0)} {files === 1 ? "file" : "files"}, {bytes(preview.size)},{" "}
              {count(preview.pieces)} pieces of {bytes(preview.pieceLength)}
            </>
          ) : (
            <Skeleton className="w-[45%]" />
          )}
        </p>
        <Field
          id="create-trackers"
          label={
            <>
              Trackers{" "}
              <span className="font-normal text-fg-3">
                · one per line; a blank line starts a new tier
              </span>
            </>
          }
          error={
            bad
              ? `${bad} isn't a tracker's address (they start with http://, https:// or udp://).`
              : problems.trackers
          }
          help="From your tracker's upload page. None makes a torrent found through the DHT only."
        >
          <Textarea
            id="create-trackers"
            value={trackers}
            onChange={(e) => setTrackers(e.target.value)}
            className="h-24 font-mono text-[11.5px]"
            spellCheck={false}
            aria-invalid={!!bad}
            autoFocus
          />
        </Field>
        <span className="flex items-start gap-2.5">
          <Checkbox
            id="create-private"
            checked={isPrivate}
            onCheckedChange={(v) => setPrivateChoice(v === true)}
            className="mt-0.5"
          />
          <label htmlFor="create-private">
            Private torrent{" "}
            <span className="text-[12.5px] text-fg-3">
              · peers come only from its trackers, never the DHT or peer exchange (private trackers
              need this)
            </span>
          </label>
        </span>
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-[1.4fr_1fr]">
          <Field id="create-comment" label="Comment" error={problems.comment}>
            <Input
              id="create-comment"
              value={comment}
              maxLength={2000}
              onChange={(e) => setComment(e.target.value)}
            />
          </Field>
          <Field
            id="create-source"
            label="Source"
            help="Only if your tracker asks for one."
            error={problems.source}
          >
            <Input
              id="create-source"
              value={sourceTag}
              maxLength={200}
              onChange={(e) => setSourceTag(e.target.value)}
            />
          </Field>
        </div>
        {advanced ? (
          <Field
            id="create-piece-size"
            label="Piece size"
            help="Automatic suits nearly everything. Some private trackers set limits."
            error={problems.pieceLength}
          >
            <Select value={String(pieceLength)} onValueChange={(v) => setPieceLength(Number(v))}>
              <SelectTrigger id="create-piece-size" className="sm:w-[220px]">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="0">Automatic</SelectItem>
                {pieceSizes.map((n) => (
                  <SelectItem key={n} value={String(n)}>
                    {bytes(n)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        ) : (
          <button
            type="button"
            onClick={() => setAdvanced(true)}
            className="cursor-pointer self-start border-0 bg-transparent p-0 text-[13px] font-[550] text-accent-text"
          >
            Show advanced
          </button>
        )}
        <div className="border-t border-border pt-3.5">
          <span className="flex items-start gap-2.5">
            <Checkbox
              id="create-seed"
              checked={seed}
              onCheckedChange={(v) => setSeed(v === true)}
              className="mt-0.5"
            />
            <label htmlFor="create-seed">
              Start seeding{" "}
              <span className="text-[12.5px] text-fg-3">
                · add it to the list, sharing from where its files are
              </span>
            </label>
          </span>
          {seed && (
            <div className="mt-3.5 grid grid-cols-1 gap-4 sm:grid-cols-[1.25fr_1fr]">
              <Field id="create-category" label="Category" error={problems.category}>
                <Select value={category} onValueChange={setCategory}>
                  <SelectTrigger id="create-category">
                    <span className="flex min-w-0 items-center gap-2">
                      <Folder className="size-3.5 flex-none text-fg-3" aria-hidden="true" />
                      <SelectValue />
                    </span>
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value={noneCategory}>No category</SelectItem>
                    {categories.map((c) => (
                      <SelectItem key={c} value={c}>
                        {c}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
              <Field id="create-tags" label="Tags">
                <TagInput id="create-tags" value={tags} onChange={setTags} known={knownTags} />
              </Field>
            </div>
          )}
        </div>
        {(problems[""] || problems.path || problems.upload || problems.files) && (
          <Notice tone="bad">
            {problems[""] || problems.path || problems.upload || problems.files}
          </Notice>
        )}
      </DialogBody>
      <DialogFooter>
        <Button onClick={onBack}>Back</Button>
        <span className="flex-1" />
        <Button
          variant="primary"
          disabled={!!bad || !!previewError || starting}
          onClick={() => void start()}
        >
          {"picked" in source ? "Upload and create" : "Create torrent"}
        </Button>
      </DialogFooter>
    </>
  );
}

// ---- the work under way

function Progress({
  target,
  onClose,
  onAnother,
}: {
  target: CreateTarget;
  onClose: () => void;
  onAnother: () => void;
}) {
  const jobs = useUploads();
  const { creations } = useFeed();
  const { data: fetched } = useQuery({
    queryKey: ["creations"],
    queryFn: () => unwrap(api.GET("/creations")),
  });
  const job = target.jobKey ? jobs.find((j) => j.key === target.jobKey) : undefined;
  // Kept here, because the upload that says it is forgotten below.
  const [followed, setFollowed] = useState(target.creationId);
  const creationId = followed ?? job?.creationId;
  const list = creations ?? fetched;
  const c = creationId ? list?.find((x) => x.id === creationId) : undefined;
  const name = c?.name ?? job?.name ?? "";
  const uploading = job && job.phase === "uploading";
  const failedUpload = job?.phase === "failed";
  const done = c?.state === "done";
  const failed = c?.state === "failed";

  // The dialog says how it ends, so no toast says it again.
  useEffect(() => {
    if (!creationId) return;
    shownInDialog.add(creationId);
    return () => {
      shownInDialog.delete(creationId);
    };
  }, [creationId]);

  // Once the torrent is made (or failed), the page needn't remember the
  // upload; but only after this dialog has noted which torrent it became.
  useEffect(() => {
    if (job?.creationId) setFollowed(job.creationId);
  }, [job?.creationId]);
  useEffect(() => {
    if (job && c && c.id === followed && !busy(c)) uploads.forget(job.key);
  }, [job, c, followed]);

  let title = "Creating the torrent";
  let line: React.ReactNode = null;
  let value = 0;
  if (uploading || failedUpload) {
    title = "Uploading";
    value = job.total ? job.sent / job.total : 0;
    line = failedUpload ? (
      <span className="text-bad">{job.error}</span>
    ) : (
      <>
        {bytes(job.sent)} of {bytes(job.total)}
        {job.retrying
          ? " · the connection dropped; trying again…"
          : " · keep this page open until it's sent"}
      </>
    );
  } else if (c && busy(c)) {
    value = c.size ? c.read / c.size : 0;
    const ahead = (list ?? []).some((x) => x.id !== c.id && x.state === "reading");
    line =
      c.state === "queued"
        ? ahead
          ? "Waiting for the torrent before it to be made."
          : "Starting…"
        : `Reading every file to work out its pieces: ${bytes(c.read)} of ${bytes(c.size)}. You can close this; it carries on.`;
  } else if (done) {
    title = "Torrent made";
    value = 1;
  } else if (failed) {
    title = "Couldn't make the torrent";
  } else if (job) {
    title = "Starting";
  } else if (list) {
    title = "Gone";
  }

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent width={560}>
        <DialogHeader title={title} description={name || undefined} />
        <DialogBody>
          {!done && !failed && title !== "Gone" && (
            <div className="flex flex-col gap-2">
              <ProgressBar
                value={value}
                size="big"
                className="w-full flex-none"
                tone={failedUpload ? "error" : "downloading"}
                label={uploading ? "Upload" : "Reading the files"}
              />
              <p className="m-0 text-[12.5px] text-fg-2 tabular-nums">{line}</p>
            </div>
          )}
          {done && c && (
            <>
              <p className="m-0 text-[13px] text-fg-2">
                {count(c.files)} {c.files === 1 ? "file" : "files"}, {bytes(c.size)},{" "}
                {count(c.pieces)} pieces of {bytes(c.pieceLength)}
                {c.private ? " · private" : ""}
              </p>
              {c.seeding ? (
                <Notice>
                  <span className="min-w-0">
                    It's in the list, seeding from{" "}
                    <span className="font-mono break-all">{c.path}</span>.
                  </span>
                </Notice>
              ) : c.error ? (
                <Notice tone="warn">{c.error}</Notice>
              ) : null}
            </>
          )}
          {failed && c?.error && <Notice tone="bad">{c.error}</Notice>}
          {title === "Gone" && (
            <p className="m-0 text-fg-2">
              This torrent isn't being made any more (dismissed, or Umbra restarted).
            </p>
          )}
        </DialogBody>
        <DialogFooter>
          {(uploading || (c && busy(c))) && (
            <Button
              onClick={async () => {
                if (job && uploading) await uploads.cancel(job.key);
                else if (c) await api.DELETE("/creations/{id}", { params: { path: { id: c.id } } });
                onClose();
              }}
            >
              Cancel it
            </Button>
          )}
          {failedUpload && (
            <Button onClick={() => uploads.retry(job.key)}>
              <RotateCw aria-hidden="true" />
              Try again
            </Button>
          )}
          {(done || failed) && <Button onClick={onAnother}>Create another</Button>}
          <span className="flex-1" />
          {done &&
            c &&
            (platform().shell ? (
              <Button
                variant="primary"
                onClick={() => void saveFrom([torrentFileHref(c.id)], "made.torrent")}
              >
                <Download aria-hidden="true" />
                Save .torrent
              </Button>
            ) : (
              <Button variant="primary" asChild>
                <a href={torrentFileHref(c.id)} download>
                  <Download aria-hidden="true" />
                  Download .torrent
                </a>
              </Button>
            ))}
          <Button variant={done ? "default" : "primary"} onClick={onClose}>
            {done || failed ? "Done" : "Close"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
