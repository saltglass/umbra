import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { ArrowDown, Magnet, Plus, Search } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { DetailPanel, type DetailTab } from "@/components/detail/DetailPanel";
import { AddDialog } from "@/components/dialogs/AddDialog";
import { CreateDialog, type CreateTarget } from "@/components/dialogs/CreateDialog";
import { LimitsDialog } from "@/components/dialogs/LimitsDialog";
import { MoveDialog, RemoveDialog } from "@/components/dialogs/RemoveMove";
import { TagsList } from "@/components/dialogs/TagInput";
import { PhoneDetail } from "@/components/phone/PhoneDetail";
import { AddFab, FilterChips, PhoneSearch, TorrentCards } from "@/components/phone/PhoneList";
import { PhoneTopBar } from "@/components/phone/PhoneTopBar";
import { Banners } from "@/components/shell/Banners";
import { Sidebar } from "@/components/shell/Sidebar";
import { StatusBar } from "@/components/shell/StatusBar";
import { downloadsQuery, Toolbar } from "@/components/shell/Toolbar";
import { TopBar } from "@/components/shell/TopBar";
import { defaultColumns } from "@/components/torrents/columns";
import { RowMenu } from "@/components/torrents/RowMenu";
import { TorrentTable, type VisibleColumn } from "@/components/torrents/TorrentTable";
import { Kbd } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DialogBody,
  DialogContent,
  DialogHeader,
  Dialog as DialogRoot,
} from "@/components/ui/dialog";
import { useActions } from "@/hooks/actions";
import { useAddFromAnywhere } from "@/hooks/anywhere";
import { useCreationToasts, useUploads, workNote } from "@/hooks/creations";
import { feed, useFeed } from "@/hooks/feed";
import { downloadFinished } from "@/hooks/notify";
import { useIsPhone } from "@/hooks/phone";
import { usePreferences } from "@/hooks/preferences";
import { useStableOrder } from "@/hooks/stableOrder";
import {
  type ColumnId,
  countAll,
  type Filter,
  filterKey,
  matches,
  parseFilter,
  type Sort,
  sortedKeys,
  sortTorrents,
  statusFilters,
  type Torrent,
} from "@/lib/torrents";

/**
 * The main screen (docs/ui-plan.md, the component tree's "/"): top bar,
 * banners, the filters, the list with its toolbar, the detail panel and
 * the status bar, all fed by the live stream.
 *
 * The view lives in the address (filter, search, sort, the torrent shown
 * and its tab), so a reload or the back button keeps it. Rows stay in
 * place while the pointer is over the list or something is ticked, and
 * the sort catches up when it leaves (or at once on a header click).
 */
export type TorrentsSearch = {
  filter?: string;
  q?: string;
  sort?: ColumnId;
  desc?: boolean;
  /** The torrent the detail panel shows. */
  t?: string;
  tab?: DetailTab;
  /** A magnet link to add (the browser's magnet handler sends it here). */
  add?: string;
};

export function validateTorrentsSearch(s: Record<string, unknown>): TorrentsSearch {
  const str = (v: unknown) => (typeof v === "string" && v !== "" ? v : undefined);
  const tabs: DetailTab[] = ["general", "trackers", "peers", "files"];
  return {
    filter: str(s.filter),
    q: str(s.q),
    sort: str(s.sort) as ColumnId | undefined,
    desc:
      typeof s.desc === "boolean"
        ? s.desc
        : s.desc === "true"
          ? true
          : s.desc === "false"
            ? false
            : undefined,
    t: str(s.t),
    tab: tabs.find((x) => x === s.tab),
    add: str(s.add),
  };
}

/** Columns that sort high to low the first time (numbers and dates). */
const textColumns = new Set<ColumnId>([
  "name",
  "status",
  "category",
  "tags",
  "tracker",
  "savePath",
  "eta",
  "queuePosition",
]);

const defaultSort: Sort = { column: "addedAt", desc: true };

export function TorrentsPage() {
  const search = useSearch({ from: "/app/" });
  const navigate = useNavigate({ from: "/" });
  const setSearch = useCallback(
    (change: Partial<TorrentsSearch>, replace = true) =>
      navigate({ search: (s: TorrentsSearch) => ({ ...s, ...change }), replace }),
    [navigate],
  );
  const qc = useQueryClient();
  const { preferences, update } = usePreferences();
  const { torrents, loaded, transfer, creations } = useFeed();
  const uploadJobs = useUploads();
  useCreationToasts(creations);
  const actions = useActions();
  const phone = useIsPhone();

  // ---- what's shown
  const all = useMemo(() => [...torrents.values()], [torrents]);
  const counts = useMemo(() => countAll(all), [all]);
  const filter = parseFilter(search.filter);
  const query = search.q ?? "";
  const sort: Sort = search.sort
    ? { column: search.sort, desc: search.desc ?? true }
    : (preferences.sort ?? defaultSort);
  const fk = filterKey(filter);
  const { column, desc } = sort;
  const sorted = useMemo(() => {
    const f = parseFilter(fk);
    return sortTorrents(
      all.filter((t) => matches(t, f, query)),
      { column, desc },
    );
  }, [all, fk, query, column, desc]);

  // The ticked torrents: only their checkboxes tick them (Dan,
  // 2026-10-29). Clicking a row shows it (?t=) without ticking it.
  const [checked, setChecked] = useState<Set<string>>(new Set());
  const [hovering, setHovering] = useState(false);
  const rows = useStableOrder(sorted, hovering || checked.size > 0, `${sort.column}:${sort.desc}`);

  // Selections and the shown torrent forget torrents that were removed.
  useEffect(() => {
    if (loaded && [...checked].some((h) => !torrents.has(h))) {
      setChecked(new Set([...checked].filter((h) => torrents.has(h))));
    }
  }, [loaded, torrents, checked]);
  const focused = search.t && torrents.has(search.t) ? search.t : undefined;
  /** Shows a torrent in the detail panel (and the address). */
  const focus = (hash: string | undefined) => {
    if (hash !== search.t) setSearch({ t: hash });
  };

  const checkedRows = rows.filter((r) => checked.has(r.hash));
  const focusedRow = focused ? torrents.get(focused) : undefined;
  /** What the actions act on: the ticked torrents, else the one shown. */
  const targets = checkedRows.length > 0 ? checkedRows : focusedRow ? [focusedRow] : [];
  // The right-click menu's: the ticked ones when the row is ticked, else
  // just the row.
  const [menuFor, setMenuFor] = useState<string>();
  const menuRow = menuFor ? torrents.get(menuFor) : undefined;
  const menuTargets = menuRow ? (checked.has(menuRow.hash) ? checkedRows : [menuRow]) : targets;
  const knownTags = useMemo(() => sortedKeys(counts.tags), [counts]);
  const { data: downloads } = useQuery(downloadsQuery);
  const categories = (downloads?.categories ?? []).map((c) => c.name);

  // ---- columns and the panel, saved with the preferences
  const visible: VisibleColumn[] = (
    preferences.columns ?? defaultColumns.map((id) => ({ id }))
  ).filter((c, i, list) => list.findIndex((x) => x.id === c.id) === i);
  if (!visible.some((c) => c.id === "name")) visible.unshift({ id: "name" });
  const panelOpen = preferences.detailPanelOpen ?? true;
  const panelHeight = preferences.detailPanelHeight ?? 300;

  // ---- dialogs
  const [dialog, setDialog] = useState<Dialog>();
  const openAdd = (text = "", files: File[] = []) => setDialog({ kind: "add", text, files });
  const dragging = useAddFromAnywhere(openAdd, dialog === undefined);
  // The browser's magnet handler opens the page with ?add=<magnet>.
  // biome-ignore lint/correctness/useExhaustiveDependencies: once per magnet handed over
  useEffect(() => {
    if (search.add) {
      openAdd(search.add);
      setSearch({ add: undefined });
    }
  }, [search.add]);

  // ---- live events
  useEffect(() => feed.onFinished(downloadFinished), []);
  useEffect(
    () =>
      feed.onSettingsChanged((group) => {
        void qc.invalidateQueries({ queryKey: ["settings", group] });
        if (group === "vpn") void qc.invalidateQueries({ queryKey: ["vpn"] });
      }),
    [qc],
  );

  // ---- the keyboard (not while typing in a field)
  const searchRef = useRef<HTMLInputElement>(null);
  /** Whether the phone's detail was opened by tapping a card (see below). */
  const openedFromList = useRef(false);
  const keys = useRef<(e: KeyboardEvent) => void>(() => {});
  keys.current = (e: KeyboardEvent) => {
    const el = e.target instanceof Element ? e.target : null;
    if (
      el?.closest(
        "input, textarea, select, [contenteditable=true], [role=dialog], [role=menu], [role=listbox]",
      )
    )
      return;
    if (e.altKey) return;
    // Space and Enter on a button, link, checkbox or tab press that, not a
    // shortcut (Space on a row's checkbox ticks it, it doesn't pause).
    if (
      (e.key === " " || e.key === "Enter") &&
      el?.closest("button, a, [role=checkbox], [role=tab]")
    )
      return;
    const mod = e.metaKey || e.ctrlKey;
    const index = focused ? rows.findIndex((r) => r.hash === focused) : -1;
    const moveTo = (i: number) => {
      const t = rows[Math.min(Math.max(i, 0), rows.length - 1)];
      if (!t) return;
      focus(t.hash);
    };
    switch (true) {
      case e.key === "/" && !mod:
        e.preventDefault();
        searchRef.current?.focus();
        break;
      case e.key === "ArrowDown" && !mod:
        e.preventDefault();
        moveTo(index + 1);
        break;
      case e.key === "ArrowUp" && !mod:
        e.preventDefault();
        moveTo(index < 0 ? 0 : index - 1);
        break;
      case e.key === " " && !mod && targets.length > 0: {
        e.preventDefault();
        const anyRunning = targets.some((t) => t.state !== "paused" && t.state !== "error");
        if (anyRunning) actions.pause(targets);
        else actions.resume(targets);
        break;
      }
      // Ctrl/Cmd+A ticks every torrent the filter shows (Dan, 2026-10-29:
      // ticking is deliberate, and this is a deliberate key).
      case e.key.toLowerCase() === "a" && mod && !e.shiftKey && rows.length > 0:
        e.preventDefault();
        setChecked(new Set(rows.map((r) => r.hash)));
        break;
      case e.key === "a" && !mod && !e.shiftKey:
        e.preventDefault();
        openAdd();
        break;
      case e.key === "Delete" && targets.length > 0:
        e.preventDefault();
        setDialog({ kind: "remove", torrents: targets });
        break;
      case e.key === "Enter" && !!focused:
        e.preventDefault();
        if (!panelOpen) update({ detailPanelOpen: true });
        break;
      case e.key === "Escape" && checked.size > 0:
        setChecked(new Set());
        break;
    }
  };
  useEffect(() => {
    const on = (e: KeyboardEvent) => keys.current(e);
    window.addEventListener("keydown", on);
    return () => window.removeEventListener("keydown", on);
  }, []);

  const onSort = (column: ColumnId) => {
    const next: Sort =
      sort.column === column
        ? { column, desc: !sort.desc }
        : { column, desc: !textColumns.has(column) };
    setHovering(false); // a header click re-sorts at once
    setSearch({ sort: next.column, desc: next.desc });
    update({ sort: next });
  };
  const onFilter = (f: Filter) =>
    setSearch({ filter: filterKey(f) === "all" ? undefined : filterKey(f) }, false);
  const clearFilters = () => setSearch({ filter: undefined, q: undefined }, false);

  const empty = !loaded ? null : all.length === 0 ? (
    <EmptyState onAdd={() => openAdd()} />
  ) : (
    <NoMatch filter={filter} query={query} onClear={clearFilters} />
  );
  const overlays = (
    <>
      {dragging && <DropOverlay />}
      {dialog?.kind === "add" && (
        <AddDialog
          initialText={dialog.text}
          initialFiles={dialog.files}
          freeSpace={transfer?.freeSpace}
          knownTags={knownTags}
          onClose={() => setDialog(undefined)}
          onCreate={() => setDialog({ kind: "create" })}
        />
      )}
      {dialog?.kind === "create" && (
        <CreateDialog
          follow={dialog.follow}
          knownTags={knownTags}
          onClose={() => setDialog(undefined)}
        />
      )}
      {dialog?.kind === "remove" && (
        <RemoveDialog torrents={dialog.torrents} onClose={() => setDialog(undefined)} />
      )}
      {dialog?.kind === "move" && (
        <MoveDialog torrents={dialog.torrents} onClose={() => setDialog(undefined)} />
      )}
      {dialog?.kind === "limits" && (
        <LimitsDialog torrents={dialog.torrents} onClose={() => setDialog(undefined)} />
      )}
      {dialog?.kind === "tags" && (
        <TagsDialog
          torrents={dialog.torrents.map((t) => torrents.get(t.hash) ?? t)}
          known={knownTags}
          onChange={(add, remove) => actions.setTags(dialog.torrents, add, remove)}
          onClose={() => setDialog(undefined)}
        />
      )}
    </>
  );

  // The phone (docs/ui-plan.md): cards, and a torrent opens full screen.
  // Opening one from the list adds a step to the history, so the phone's
  // own back gesture returns to the list too.
  if (phone) {
    return (
      <div className="flex h-full flex-col">
        {focusedRow ? (
          <PhoneDetail
            t={focusedRow}
            tab={search.tab ?? "general"}
            onTab={(tab) => setSearch({ tab })}
            onBack={() => {
              if (openedFromList.current) window.history.back();
              else setSearch({ t: undefined, tab: undefined });
              openedFromList.current = false;
            }}
            categories={categories}
            tags={knownTags}
            onRemove={() => setDialog({ kind: "remove", torrents: [focusedRow] })}
            onMove={() => setDialog({ kind: "move", torrents: [focusedRow] })}
            onEditTags={() => setDialog({ kind: "tags", torrents: [focusedRow] })}
            onLimits={() => setDialog({ kind: "limits", torrents: [focusedRow] })}
          />
        ) : (
          <>
            <PhoneTopBar transfer={transfer} />
            <Banners
              transfer={transfer}
              onFreeUpSpace={() => {
                setSearch({ filter: "seeding", q: undefined, sort: "size", desc: true }, false);
              }}
            />
            <main className="flex min-h-0 flex-1 flex-col">
              <h1 className="sr-only">Torrents</h1>
              <PhoneSearch
                query={query}
                onQuery={(q) => setSearch({ q: q || undefined })}
                searchRef={searchRef}
                transfer={transfer}
              />
              <FilterChips counts={counts} filter={filter} onFilter={onFilter} />
              <TorrentCards
                rows={sorted}
                onOpen={(hash) => {
                  openedFromList.current = true;
                  setSearch({ t: hash, tab: undefined }, false);
                }}
                empty={empty}
              />
              {all.length > 0 && <AddFab onClick={() => openAdd()} />}
            </main>
          </>
        )}
        {overlays}
      </div>
    );
  }

  return (
    <div className="flex h-full flex-col">
      <TopBar
        query={query}
        onQuery={(q) => setSearch({ q: q || undefined })}
        searchRef={searchRef}
        transfer={transfer}
      />
      <Banners
        transfer={transfer}
        onFreeUpSpace={() => {
          setSearch({ filter: "seeding", q: undefined, sort: "size", desc: true }, false);
        }}
      />
      <div className="flex min-h-0 flex-1">
        <Sidebar
          counts={counts}
          filter={filter}
          onFilter={onFilter}
          collapsed={preferences.sidebarCollapsed ?? false}
          onCollapse={(c) => update({ sidebarCollapsed: c })}
        />
        <main className="flex min-w-0 flex-1 flex-col bg-bg">
          <h1 className="sr-only">Torrents</h1>
          <Toolbar
            targets={targets}
            shown={rows.length}
            total={all.length}
            visible={visible}
            knownTags={knownTags}
            onColumns={(cols) => update({ columns: cols })}
            onClear={() => setChecked(new Set())}
            onAdd={() => openAdd()}
            onCreate={() => setDialog({ kind: "create" })}
            onRemove={() => setDialog({ kind: "remove", torrents: targets })}
            onMove={() => setDialog({ kind: "move", torrents: targets })}
          />
          <RowMenu
            targets={menuTargets}
            onTarget={(hash) => {
              setMenuFor(hash);
              if (!checked.has(hash)) focus(hash);
            }}
            categories={categories}
            tags={knownTags}
            onRemove={() => setDialog({ kind: "remove", torrents: menuTargets })}
            onMove={() => setDialog({ kind: "move", torrents: menuTargets })}
            onEditTags={() => setDialog({ kind: "tags", torrents: menuTargets })}
            onLimits={() => setDialog({ kind: "limits", torrents: menuTargets })}
          >
            <TorrentTable
              rows={rows}
              visible={visible}
              sort={sort}
              onSort={onSort}
              onResize={(id, width) =>
                update({
                  columns: visible.map((c) =>
                    c.id === id ? { id, ...(width ? { width } : {}) } : c,
                  ),
                })
              }
              checked={checked}
              focused={focused}
              onCheck={setChecked}
              onFocus={focus}
              onOpen={(hash) => {
                focus(hash);
                if (!panelOpen) update({ detailPanelOpen: true });
              }}
              onHover={setHovering}
              empty={empty}
            />
          </RowMenu>
          <DetailPanel
            torrent={focusedRow}
            selected={checkedRows.length > 1 ? checkedRows : focusedRow ? [focusedRow] : []}
            tab={search.tab ?? "general"}
            onTab={(tab) => setSearch({ tab })}
            height={panelHeight}
            onHeight={(h) => update({ detailPanelHeight: h })}
            open={panelOpen}
            onOpen={(open) => update({ detailPanelOpen: open })}
            onRemove={(t) => setDialog({ kind: "remove", torrents: [t] })}
          />
        </main>
      </div>
      <StatusBar
        transfer={transfer}
        note={(() => {
          const n = workNote(uploadJobs, creations);
          return n
            ? {
                label: n.label,
                onClick: () =>
                  setDialog({
                    kind: "create",
                    follow: { jobKey: n.jobKey, creationId: n.creationId },
                  }),
              }
            : undefined;
        })()}
      />
      {overlays}
    </div>
  );
}

type Dialog =
  | { kind: "add"; text: string; files: File[] }
  | { kind: "create"; follow?: CreateTarget }
  | { kind: "remove" | "move" | "tags" | "limits"; torrents: Torrent[] };

/** The design's drop overlay, while files are dragged over the window. */
function DropOverlay() {
  return (
    <div aria-hidden="true" className="pointer-events-none fixed inset-0 z-[80]">
      <div className="absolute inset-0 bg-[var(--scrim)] backdrop-blur-[3px]" />
      <div className="absolute inset-[18px] flex flex-col items-center justify-center gap-3.5 rounded-xl border-2 border-dashed border-accent bg-accent/8 text-center text-fg">
        <div className="flex size-[84px] items-center justify-center rounded-xl bg-grad text-ink">
          <ArrowDown className="size-[38px]" strokeWidth={2} aria-hidden="true" />
        </div>
        <div className="text-2xl font-bold tracking-[-0.015em]">Drop to add torrents</div>
        <div className="text-sm text-fg-2">
          .torrent files — you’ll choose a category and files next
        </div>
      </div>
    </div>
  );
}

function TagsDialog({
  torrents,
  known,
  onChange,
  onClose,
}: {
  torrents: Torrent[];
  known: string[];
  onChange: (add: string[], remove: string[]) => void;
  onClose: () => void;
}) {
  return (
    <DialogRoot open onOpenChange={(o) => !o && onClose()}>
      <DialogContent width={340}>
        <DialogHeader title="Tags" />
        <DialogBody>
          <TagsList torrents={torrents} known={known} onChange={onChange} />
        </DialogBody>
      </DialogContent>
    </DialogRoot>
  );
}

function EmptyState({ onAdd }: { onAdd: () => void }) {
  return (
    <div className="absolute inset-x-0 top-[30px] bottom-0 flex flex-col items-center justify-center gap-3.5 px-4 text-center">
      <div className="flex size-16 items-center justify-center rounded-xl border border-border-2 bg-panel text-accent-text">
        <Magnet className="size-5" aria-hidden="true" />
      </div>
      <div>
        <div className="text-lg font-[650] tracking-[-0.01em]">No torrents yet</div>
        <div className="mt-1 text-fg-2">Add your first torrent to get started.</div>
      </div>
      <Button variant="primary" size="lg" onClick={onAdd}>
        <Plus aria-hidden="true" />
        Add a torrent
      </Button>
      <div className="max-w-[340px] text-[12.5px] leading-normal text-fg-3">
        Or drop a .torrent file anywhere on this page, or paste a magnet link. Press <Kbd>a</Kbd> to
        open the add dialog.
      </div>
    </div>
  );
}

function NoMatch({
  filter,
  query,
  onClear,
}: {
  filter: Filter;
  query: string;
  onClear: () => void;
}) {
  const where =
    filter.kind === "status"
      ? filter.status === "all"
        ? "your list"
        : (statusFilters.find((f) => f.id === filter.status)?.label ?? "")
      : filter.value || "this filter";
  return (
    <div className="absolute inset-x-0 top-[30px] bottom-0 flex flex-col items-center justify-center gap-3 px-4 text-center">
      <div className="flex size-14 items-center justify-center rounded-lg border border-border-2 bg-panel text-fg-3">
        <Search className="size-5" aria-hidden="true" />
      </div>
      <div>
        <div className="text-base font-[650]">No torrents match</div>
        <div className="mt-1 text-fg-2">
          {query ? `Nothing in ${where} is named “${query}”.` : `Nothing in ${where} right now.`}
        </div>
      </div>
      <Button onClick={onClear}>Clear filters</Button>
    </div>
  );
}
