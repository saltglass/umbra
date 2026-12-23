import {
  ArrowDown,
  ArrowDownToLine,
  ArrowRight,
  ArrowUp,
  ArrowUpToLine,
  CircleCheck,
  Copy,
  Download,
  File,
  Folder,
  FolderOpen,
  Gauge,
  Hash,
  ListOrdered,
  Magnet,
  Pause,
  Play,
  RefreshCw,
  Tag,
  Trash2,
  Upload,
  Zap,
} from "lucide-react";
import type { ComponentType, ReactNode } from "react";
import { toast } from "sonner";
import { api, unwrap } from "@/api/client";
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuSeparator,
  ContextMenuSub,
  ContextMenuSubContent,
  ContextMenuSubTrigger,
  ContextMenuTrigger,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
  MenuShortcut,
} from "@/components/ui/menu";
import { useActions } from "@/hooks/actions";
import { download, torrentDataHref, useFileDownloads } from "@/hooks/download";
import { saveFrom, showInFolder } from "@/hooks/files";
import { errorText, useTorrentAction } from "@/hooks/torrents";
import type { Torrent } from "@/lib/torrents";
import { urlBase } from "@/lib/utils";
import { platform } from "@/platform";

/** What the menus need: the torrents, the names to offer, the dialogs. */
type MenuProps = {
  /** The torrents the menu acts on now. */
  targets: Torrent[];
  categories: string[];
  tags: string[];
  onRemove: () => void;
  onMove: () => void;
  onEditTags: () => void;
  onLimits: () => void;
};

/**
 * The right-click menu (the design's context menu): the same actions as
 * the toolbar, for the selection. Right-clicking a row that isn't
 * selected selects just it first (onTarget).
 */
export function RowMenu({
  children,
  onTarget,
  ...props
}: MenuProps & {
  children: ReactNode;
  /** Called with the row right-clicked (its hash), before the menu opens. */
  onTarget: (hash: string) => void;
}) {
  return (
    <ContextMenu>
      <ContextMenuTrigger
        className="flex min-h-0 flex-1 flex-col"
        onContextMenu={(e) => {
          const row = (e.target as HTMLElement).closest<HTMLElement>("[data-hash]");
          if (!row?.dataset.hash) {
            e.preventDefault(); // not on a row: no menu
            return;
          }
          onTarget(row.dataset.hash);
        }}
      >
        {children}
      </ContextMenuTrigger>
      <ContextMenuContent className="w-[236px]">
        <MenuItems kit={contextKit} shortcuts {...props} />
      </ContextMenuContent>
    </ContextMenu>
  );
}

/** The same menu from a button (the phone detail's ⋯). */
export function MoreMenu({ trigger, ...props }: MenuProps & { trigger: ReactNode }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>{trigger}</DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-[236px]">
        <MenuItems kit={dropdownKit} {...props} />
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

// The two kinds of menu take the same items, drawn with their own parts.
type Kit = {
  Item: ComponentType<{
    children: ReactNode;
    onSelect?: () => void;
    danger?: boolean;
    disabled?: boolean;
  }>;
  Separator: ComponentType;
  Sub: ComponentType<{ children: ReactNode }>;
  SubTrigger: ComponentType<{ children: ReactNode }>;
  SubContent: ComponentType<{ children: ReactNode; className?: string }>;
};
const contextKit: Kit = {
  Item: ContextMenuItem,
  Separator: ContextMenuSeparator,
  Sub: ContextMenuSub,
  SubTrigger: ContextMenuSubTrigger,
  SubContent: ContextMenuSubContent,
};
const dropdownKit: Kit = {
  Item: DropdownMenuItem,
  Separator: DropdownMenuSeparator,
  Sub: DropdownMenuSub,
  SubTrigger: DropdownMenuSubTrigger,
  SubContent: DropdownMenuSubContent,
};

function MenuItems({
  kit: K,
  shortcuts,
  targets,
  categories,
  tags,
  onRemove,
  onMove,
  onEditTags,
  onLimits,
}: MenuProps & { kit: Kit; shortcuts?: boolean }) {
  const act = useTorrentAction();
  const actions = useActions();
  const hashes = targets.map((t) => t.hash);
  const run = (action: Parameters<typeof act.mutate>[0]["action"]) =>
    act.mutate({ action, hashes });
  const one = targets.length === 1 ? targets[0] : undefined;
  const downloads = useFileDownloads();

  const copy = async (what: string, text: () => Promise<string> | string) => {
    try {
      await navigator.clipboard.writeText(await text());
      toast.success(`${what} copied`);
    } catch (err) {
      toast.error(
        err instanceof Error && err.name === "NotAllowedError"
          ? "The browser didn't allow copying."
          : errorText(err),
      );
    }
  };
  const magnets = async () => {
    const links = [];
    for (const h of hashes) {
      const r = await unwrap(api.GET("/torrents/{hash}/magnet", { params: { path: { hash: h } } }));
      links.push(r.magnet);
    }
    return links.join("\n");
  };
  const exportFile = () => {
    const hrefs = hashes.map((h) => `${urlBase()}/api/v1/torrents/${h}/file`);
    if (platform().shell) {
      void saveFrom(hrefs, "export.torrent");
      return;
    }
    for (const href of hrefs) {
      const a = document.createElement("a");
      a.href = href;
      a.download = "";
      a.click();
    }
  };

  return (
    <>
      <K.Item onSelect={() => actions.pause(targets)}>
        <Pause aria-hidden="true" />
        Pause
        {shortcuts && <MenuShortcut>Space</MenuShortcut>}
      </K.Item>
      <K.Item onSelect={() => actions.resume(targets)}>
        <Play aria-hidden="true" />
        Resume
      </K.Item>
      <K.Item onSelect={() => run("forceStart")}>
        <Zap aria-hidden="true" />
        Force start
      </K.Item>
      <K.Item danger onSelect={onRemove}>
        <Trash2 aria-hidden="true" />
        Remove…
        {shortcuts && <MenuShortcut>Del</MenuShortcut>}
      </K.Item>
      <K.Separator />
      <K.Item onSelect={() => run("recheck")}>
        <CircleCheck aria-hidden="true" />
        Recheck
      </K.Item>
      <K.Item onSelect={() => run("reannounce")}>
        <RefreshCw aria-hidden="true" />
        Reannounce
      </K.Item>
      <K.Sub>
        <K.SubTrigger>
          <Folder aria-hidden="true" />
          Set category
        </K.SubTrigger>
        <K.SubContent>
          {categories.map((c) => (
            <K.Item key={c} onSelect={() => actions.setCategory(targets, c)}>
              <Folder aria-hidden="true" />
              {c}
            </K.Item>
          ))}
          {categories.length > 0 && <K.Separator />}
          <K.Item onSelect={() => actions.setCategory(targets, "")}>No category</K.Item>
        </K.SubContent>
      </K.Sub>
      <K.Sub>
        <K.SubTrigger>
          <Tag aria-hidden="true" />
          Tags
        </K.SubTrigger>
        <K.SubContent>
          {tags.map((tag) => {
            const all = targets.every((t) => t.tags.includes(tag));
            return (
              <K.Item
                key={tag}
                onSelect={() =>
                  all ? actions.setTags(targets, [], [tag]) : actions.setTags(targets, [tag], [])
                }
              >
                <Tag aria-hidden="true" className={all ? "!text-accent-text" : undefined} />
                {all ? `Remove ${tag}` : `Add ${tag}`}
              </K.Item>
            );
          })}
          {tags.length > 0 && <K.Separator />}
          <K.Item onSelect={onEditTags}>Edit tags…</K.Item>
        </K.SubContent>
      </K.Sub>
      <K.Item onSelect={onMove}>
        <ArrowRight aria-hidden="true" />
        Move to…
      </K.Item>
      <K.Item onSelect={onLimits}>
        <Gauge aria-hidden="true" />
        Limits…
      </K.Item>
      <K.Separator />
      <K.Sub>
        <K.SubTrigger>
          <ListOrdered aria-hidden="true" />
          Queue
        </K.SubTrigger>
        <K.SubContent>
          <K.Item onSelect={() => run("queueTop")}>
            <ArrowUpToLine aria-hidden="true" />
            Move to top
          </K.Item>
          <K.Item onSelect={() => run("queueUp")}>
            <ArrowUp aria-hidden="true" />
            Move up
          </K.Item>
          <K.Item onSelect={() => run("queueDown")}>
            <ArrowDown aria-hidden="true" />
            Move down
          </K.Item>
          <K.Item onSelect={() => run("queueBottom")}>
            <ArrowDownToLine aria-hidden="true" />
            Move to bottom
          </K.Item>
        </K.SubContent>
      </K.Sub>
      <K.Sub>
        <K.SubTrigger>
          <Copy aria-hidden="true" />
          Copy
        </K.SubTrigger>
        <K.SubContent className="w-[196px]">
          <K.Item onSelect={() => void copy(one ? "Magnet link" : "Magnet links", magnets)}>
            <Magnet aria-hidden="true" />
            Magnet link
          </K.Item>
          <K.Item onSelect={() => void copy("Info hash", () => hashes.join("\n"))}>
            <Hash aria-hidden="true" />
            Info hash
          </K.Item>
          <K.Item onSelect={() => void copy("Name", () => targets.map((t) => t.name).join("\n"))}>
            <File aria-hidden="true" />
            Name
          </K.Item>
        </K.SubContent>
      </K.Sub>
      <K.Item onSelect={exportFile} disabled={targets.some((t) => t.state === "fetchingDetails")}>
        <Upload aria-hidden="true" />
        Export .torrent
      </K.Item>
      {platform().shell ? (
        <K.Item
          onSelect={() => one && void showInFolder(one.hash)}
          disabled={!one || one.state === "fetchingDetails"}
        >
          <FolderOpen aria-hidden="true" />
          Show in folder
        </K.Item>
      ) : (
        downloads && (
          <K.Item
            onSelect={() => one && void download(torrentDataHref(one.hash))}
            disabled={!one || !savable(one)}
          >
            <Download aria-hidden="true" />
            Save to this computer
          </K.Item>
        )
      )}
    </>
  );
}

/**
 * Whether a torrent's files can be saved to this computer (M10): all of
 * it there (skipped files aside), and nothing being done to its files.
 * The server checks again, and says why not.
 */
export function savable(t: Torrent) {
  return (
    t.progress >= 1 &&
    !["checking", "moving", "fetchingDetails", "missingFiles", "error"].includes(t.state)
  );
}
