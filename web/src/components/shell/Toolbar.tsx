import { queryOptions, useQuery } from "@tanstack/react-query";
import {
  ArrowDown,
  ArrowDownToLine,
  ArrowRight,
  ArrowUp,
  ArrowUpToLine,
  ChevronDown,
  Folder,
  FolderPlus,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Tag,
  Trash2,
  X,
  Zap,
} from "lucide-react";
import { api, unwrap } from "@/api/client";
import { Kbd } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/menu";
import { useActions } from "@/hooks/actions";
import { useTorrentAction } from "@/hooks/torrents";
import type { Torrent } from "@/lib/torrents";
import { cn } from "@/lib/utils";
import { TagsEditor } from "../dialogs/TagInput";
import { ColumnsMenu } from "../torrents/ColumnsMenu";
import type { VisibleColumn } from "../torrents/TorrentTable";

/**
 * Above the list (umbra.css .toolbar): Add, Pause, Resume, Remove, the
 * count and Columns; with several torrents selected, the bulk bar instead
 * (.toolbar.bulk). Pause, resume, category and tags offer Undo.
 */
export const downloadsQuery = queryOptions({
  queryKey: ["settings", "downloads"],
  queryFn: () => unwrap(api.GET("/settings/downloads")),
});

export function Toolbar({
  targets,
  shown,
  total,
  visible,
  knownTags,
  onColumns,
  onClear,
  onAdd,
  onCreate,
  onRemove,
  onMove,
}: {
  /** The torrents the buttons act on: those selected. */
  targets: Torrent[];
  shown: number;
  total: number;
  visible: VisibleColumn[];
  knownTags: string[];
  onColumns: (cols: VisibleColumn[] | undefined) => void;
  onClear: () => void;
  onAdd: () => void;
  /** Create torrent… (M8), from the menu beside Add. */
  onCreate: () => void;
  onRemove: () => void;
  onMove: () => void;
}) {
  const act = useTorrentAction();
  const actions = useActions();
  const run = (action: Parameters<typeof act.mutate>[0]["action"]) =>
    act.mutate({ action, hashes: targets.map((t) => t.hash) });
  const none = targets.length === 0;

  if (targets.length > 1) {
    return (
      <div
        role="toolbar"
        aria-label="Selected torrents"
        className={cn(
          "flex h-12 flex-none items-center gap-1.5 overflow-x-auto border-b border-accent/40 px-3",
          "bg-[linear-gradient(90deg,color-mix(in_srgb,var(--accent)_14%,transparent),color-mix(in_srgb,var(--accent-2)_6%,transparent))]",
        )}
      >
        <span className="mr-1.5 ml-1 font-[650] whitespace-nowrap">{targets.length} selected</span>
        <Button variant="ghost" onClick={() => actions.pause(targets)}>
          <Pause aria-hidden="true" />
          Pause
        </Button>
        <Button variant="ghost" onClick={() => actions.resume(targets)}>
          <Play aria-hidden="true" />
          Resume
        </Button>
        <Button variant="ghost" onClick={onRemove}>
          <Trash2 aria-hidden="true" />
          Remove
        </Button>
        <span className="mx-1 h-5 w-px flex-none bg-border-2" />
        <CategoryMenu onSet={(c) => actions.setCategory(targets, c)} />
        <TagsEditor
          torrents={targets}
          known={knownTags}
          onChange={(add, remove) => actions.setTags(targets, add, remove)}
          trigger={
            <Button variant="ghost">
              <Tag aria-hidden="true" />
              Tags
            </Button>
          }
        />
        <Button variant="ghost" onClick={onMove}>
          <ArrowRight aria-hidden="true" />
          Move
        </Button>
        <MoreMenu run={run} />
        <span className="flex-1" />
        <Button variant="ghost" onClick={onClear}>
          <X aria-hidden="true" />
          Clear selection
        </Button>
      </div>
    );
  }

  return (
    <div
      role="toolbar"
      aria-label="Torrents"
      className="flex h-12 flex-none items-center gap-1.5 border-b border-border px-3"
    >
      <span className="inline-flex">
        <Button variant="primary" className="rounded-r-none" onClick={onAdd}>
          <Plus aria-hidden="true" />
          Add
          <Kbd className="border-transparent bg-[rgba(0,0,0,0.18)] text-ink">a</Kbd>
        </Button>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant="primary"
              size="icon"
              aria-label="More ways to add"
              className="w-6 rounded-l-none border-l border-l-[rgba(0,0,0,0.18)]"
            >
              <ChevronDown aria-hidden="true" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start">
            <DropdownMenuItem onSelect={onAdd}>
              <Plus aria-hidden="true" />
              Add torrents…
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={onCreate}>
              <FolderPlus aria-hidden="true" />
              Create torrent…
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </span>
      <span className="mx-1.5 h-5 w-px flex-none bg-border-2" />
      <Button variant="ghost" disabled={none} onClick={() => actions.pause(targets)}>
        <Pause aria-hidden="true" />
        Pause
      </Button>
      <Button variant="ghost" disabled={none} onClick={() => actions.resume(targets)}>
        <Play aria-hidden="true" />
        Resume
      </Button>
      <Button variant="ghost" disabled={none} onClick={onRemove}>
        <Trash2 aria-hidden="true" />
        Remove
      </Button>
      <span className="flex-1" />
      <span className="mr-2 text-xs whitespace-nowrap text-fg-3">
        {shown === total
          ? `${total.toLocaleString()} torrents`
          : `${shown.toLocaleString()} of ${total.toLocaleString()} torrents`}
      </span>
      <ColumnsMenu visible={visible} onChange={onColumns} />
    </div>
  );
}

function CategoryMenu({ onSet }: { onSet: (category: string) => void }) {
  const { data } = useQuery(downloadsQuery);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost">
          <Folder aria-hidden="true" />
          Set category
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start">
        {(data?.categories ?? []).map((c) => (
          <DropdownMenuItem key={c.name} onSelect={() => onSet(c.name)}>
            <Folder aria-hidden="true" />
            {c.name}
          </DropdownMenuItem>
        ))}
        {(data?.categories.length ?? 0) > 0 && <DropdownMenuSeparator />}
        <DropdownMenuItem onSelect={() => onSet("")}>No category</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function MoreMenu({
  run,
}: {
  run: (
    a:
      | "forceStart"
      | "recheck"
      | "reannounce"
      | "queueTop"
      | "queueUp"
      | "queueDown"
      | "queueBottom",
  ) => void;
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost">
          More
          <ChevronDown className="!size-3.5" aria-hidden="true" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start">
        <DropdownMenuItem onSelect={() => run("forceStart")}>
          <Zap aria-hidden="true" />
          Force start
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => run("recheck")}>
          <RefreshCw aria-hidden="true" />
          Check files again
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => run("reannounce")}>
          <RefreshCw aria-hidden="true" />
          Reannounce
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem onSelect={() => run("queueTop")}>
          <ArrowUpToLine aria-hidden="true" />
          Move to top
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => run("queueUp")}>
          <ArrowUp aria-hidden="true" />
          Move up
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => run("queueDown")}>
          <ArrowDown aria-hidden="true" />
          Move down
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => run("queueBottom")}>
          <ArrowDownToLine aria-hidden="true" />
          Move to bottom
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
