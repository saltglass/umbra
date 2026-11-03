import { useVirtualizer } from "@tanstack/react-virtual";
import { ArrowDown, ArrowUp, Folder, Plus, Search, Tag } from "lucide-react";
import { type ReactNode, type Ref, useId, useRef } from "react";
import { SpeedPopover } from "@/components/shell/Popovers";
import type { Transfer } from "@/hooks/feed";
import { dash, percent, speed } from "@/lib/format";
import {
  type Counts,
  type Filter,
  filterKey,
  noteOf,
  sortedKeys,
  states,
  statusFilters,
  type Torrent,
} from "@/lib/torrents";
import { cn } from "@/lib/utils";
import { ProgressBar } from "../ui/progress";

/**
 * The phone's list screen (the design's Phone artboard, list): the name
 * filter and total download speed (its popover sets the limits), filter
 * chips, a card per torrent, and the floating Add button.
 */
export function PhoneSearch({
  query,
  onQuery,
  searchRef,
  transfer,
}: {
  query: string;
  onQuery: (q: string) => void;
  searchRef: Ref<HTMLInputElement>;
  transfer?: Transfer;
}) {
  const id = useId();
  return (
    <div className="flex flex-none gap-2 px-3 pt-2.5">
      <div className="relative min-w-0 flex-1">
        <Search className="absolute top-3 left-3 size-4 text-fg-3" aria-hidden="true" />
        <label htmlFor={id} className="sr-only">
          Filter torrents by name
        </label>
        <input
          id={id}
          ref={searchRef}
          type="search"
          value={query}
          onChange={(e) => onQuery(e.target.value)}
          placeholder="Filter by name"
          className="h-10 w-full rounded-md border border-border-2 bg-panel-2 pr-3 pl-9 text-base text-fg outline-none placeholder:text-fg-3 focus:border-accent focus:shadow-[0_0_0_3px_var(--focus-ring)] sm:text-[13px]"
        />
      </div>
      <SpeedPopover
        trigger={
          <button
            type="button"
            aria-label={`Speed limits: down ${speed(transfer?.downSpeed, "0 B/s")}, up ${speed(transfer?.upSpeed, "0 B/s")}`}
            className="inline-flex h-10 flex-none cursor-pointer items-center gap-1.5 rounded-md border border-border-2 bg-panel-2 px-3 font-mono text-[12.5px] font-medium text-fg tabular-nums"
          >
            <ArrowDown className="size-4 text-down" aria-hidden="true" />
            {speed(transfer?.downSpeed, "0 B/s")}
          </button>
        }
      />
    </div>
  );
}

/**
 * The filters as a row of chips that scrolls sideways: the statuses (Queued
 * and Errors only when there are some), then categories and tags.
 */
export function FilterChips({
  counts,
  filter,
  onFilter,
}: {
  counts: Counts;
  filter: Filter;
  onFilter: (f: Filter) => void;
}) {
  const current = filterKey(filter);
  const chip = (
    key: string,
    f: Filter,
    name: string,
    label: ReactNode,
    n: number,
    error?: boolean,
  ) => (
    <button
      key={key}
      aria-label={`${name} (${n.toLocaleString()})`}
      type="button"
      aria-pressed={current === key}
      onClick={() => onFilter(f)}
      className={cn(
        "inline-flex h-8 flex-none cursor-pointer items-center gap-1.5 rounded-full border border-border-2 bg-panel-2 px-3 text-[13px] font-medium whitespace-nowrap text-fg-2 [&>svg]:size-3.5",
        current === key && "border-accent bg-sel text-fg",
        error && "border-bad/50 text-bad",
      )}
    >
      {label}
      <span className={cn("font-mono text-xs tabular-nums", !error && "text-fg-3")}>
        {n.toLocaleString()}
      </span>
    </button>
  );
  return (
    <div
      role="toolbar"
      aria-label="Filters"
      className="flex flex-none gap-1.5 overflow-x-auto px-3 pt-2.5 pb-2 [scrollbar-width:none]"
    >
      {statusFilters
        .filter(
          (s) =>
            !(s.id === "queued" || s.id === "errors") ||
            counts.status[s.id] > 0 ||
            current === s.id,
        )
        .map((s) => {
          const Icon = s.id === "downloading" ? ArrowDown : s.id === "seeding" ? ArrowUp : null;
          return chip(
            s.id,
            { kind: "status", status: s.id },
            s.label,
            <>
              {Icon && <Icon aria-hidden="true" />}
              {s.label}
            </>,
            counts.status[s.id],
            s.id === "errors" && counts.status.errors > 0,
          );
        })}
      {sortedKeys(counts.categories).map((c) =>
        chip(
          `category:${c}`,
          { kind: "category", value: c },
          c,
          <>
            <Folder aria-hidden="true" />
            {c}
          </>,
          counts.categories.get(c) ?? 0,
        ),
      )}
      {sortedKeys(counts.tags).map((t) =>
        chip(
          `tag:${t}`,
          { kind: "tag", value: t },
          t,
          <>
            <Tag aria-hidden="true" />
            {t}
          </>,
          counts.tags.get(t) ?? 0,
        ),
      )}
    </div>
  );
}

/** A card per torrent; only the cards on screen are drawn. Tap to open. */
export function TorrentCards({
  rows,
  onOpen,
  empty,
}: {
  rows: Torrent[];
  onOpen: (hash: string) => void;
  /** Shown when there are no rows (the empty and no-match states). */
  empty?: ReactNode;
}) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const v = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => 104,
    getItemKey: (i) => rows[i]?.hash ?? i,
    overscan: 6,
  });
  return (
    <div ref={scrollRef} className="relative min-h-0 flex-1 overflow-auto pt-0.5 pb-24">
      {rows.length === 0 && empty}
      <ul
        className="relative m-0 list-none p-0"
        style={{ height: v.getTotalSize() }}
        aria-label="Torrents"
      >
        {v.getVirtualItems().map((it) => {
          const t = rows[it.index];
          if (!t) return null;
          return (
            <li
              key={it.key}
              data-index={it.index}
              ref={v.measureElement}
              className="absolute top-0 left-0 w-full px-3 pb-2"
              style={{ transform: `translateY(${it.start}px)` }}
            >
              <Card t={t} onOpen={() => onOpen(t.hash)} />
            </li>
          );
        })}
      </ul>
    </div>
  );
}

function Card({ t, onOpen }: { t: Torrent; onOpen: () => void }) {
  const s = states[t.state];
  const fetching = t.state === "fetchingDetails";
  return (
    <button
      type="button"
      data-hash={t.hash}
      onClick={onOpen}
      className="flex w-full cursor-pointer flex-col gap-2 rounded-lg border border-border bg-panel px-3.5 py-3 text-left text-fg active:bg-hover"
    >
      <span className="w-full truncate text-sm leading-[1.3] font-semibold">{t.name}</span>
      <span className="flex w-full items-center gap-2">
        <ProgressBar value={t.progress} tone={s.bar} size="xs" label="Progress" />
        <span className="w-[38px] text-right font-mono text-xs text-fg-2 tabular-nums">
          {fetching ? dash : percent(t.progress)}
        </span>
      </span>
      <span className="flex w-full items-center justify-between gap-2">
        <span className={cn("inline-flex min-w-0 items-center gap-1.5 font-medium", s.text)}>
          <s.icon className="size-3.5 flex-none" aria-hidden="true" />
          <span className="truncate">{s.label}</span>
        </span>
        <span className="flex-none font-mono text-xs text-fg-2 tabular-nums">
          <span className="text-down">↓</span> {speed(t.downSpeed)}
          <span className="ml-1.5 text-up">↑</span> {speed(t.upSpeed)}
        </span>
      </span>
      {noteOf(t) && <span className={cn("text-xs", noteOf(t)?.tone)}>{noteOf(t)?.text}</span>}
    </button>
  );
}

/** The floating Add button (umbra.css .fab). */
export function AddFab({ onClick }: { onClick: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="fixed right-4 bottom-[calc(20px+env(safe-area-inset-bottom))] z-20 flex h-[52px] cursor-pointer items-center gap-2 rounded-full border-0 bg-grad pr-5 pl-4 text-sm font-bold text-ink shadow-[0_8px_24px_color-mix(in_srgb,var(--accent)_45%,transparent)]"
    >
      <Plus className="size-5" aria-hidden="true" />
      Add
    </button>
  );
}
