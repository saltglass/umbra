import { useVirtualizer } from "@tanstack/react-virtual";
import { ChevronDown, ChevronUp } from "lucide-react";
import {
  type ReactNode,
  type PointerEvent as ReactPointerEvent,
  useEffect,
  useRef,
  useState,
} from "react";
import { Checkbox } from "@/components/ui/checkbox";
import { type ColumnId, noteOf, type Sort, type Torrent } from "@/lib/torrents";
import { cn } from "@/lib/utils";
import { type Column, columnById } from "./columns";

/**
 * The torrent list (umbra.css .tbl, .tr, .c): a CSS-grid row per torrent,
 * only the rows on screen drawn (a list can hold thousands), a header that
 * stays put, sorting by clicking a header, resizing by dragging a header's
 * edge. Clicking a row shows it (the detail panel); only its checkbox
 * ticks it (Dan, 2026-10-29: ticking is deliberate), Shift-clicking a
 * checkbox ticks the range from the last one clicked. From the keyboard
 * the list is one Tab stop (the shown row's checkbox) and ↑/↓ move the
 * keyboard from row to row. The page decides the rows' order and what the
 * ticks do.
 */
export type VisibleColumn = { id: ColumnId; width?: number };

// Two lines: the name, then its progress line (M7); three with a note.
const rowHeight = 46;
const tallRowHeight = 60; // with a note line under the name (noteOf)
const headerHeight = 32;
const checkWidth = 36;

export function TorrentTable({
  rows,
  visible,
  sort,
  onSort,
  onResize,
  checked,
  focused,
  onCheck,
  onFocus,
  onOpen,
  onHover,
  empty,
}: {
  rows: Torrent[];
  visible: VisibleColumn[];
  sort: Sort;
  onSort: (column: ColumnId) => void;
  onResize: (column: ColumnId, width: number | undefined) => void;
  /** The ticked torrents. */
  checked: ReadonlySet<string>;
  /** The torrent the detail panel shows (the last one clicked). */
  focused?: string;
  onCheck: (checked: Set<string>) => void;
  onFocus: (hash: string) => void;
  onOpen: (hash: string) => void;
  /** Whether the pointer is over the list (rows stay put meanwhile). */
  onHover: (over: boolean) => void;
  /** Shown instead of rows: no torrents, or none match. */
  empty?: ReactNode;
}) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const [drag, setDrag] = useState<{ id: ColumnId; width: number }>();
  // Each shown column with its width: the saved one, else its default.
  const cols: Column[] = visible.flatMap((v) => {
    const c = columnById.get(v.id);
    return c ? [{ ...c, width: v.width ?? c.width }] : [];
  });
  const widthOf = (c: Column) => (drag?.id === c.id ? drag.width : c.width);
  const template = [
    `${checkWidth}px`,
    ...cols.map((c) => (c.grow ? `minmax(${widthOf(c)}px,1fr)` : `${widthOf(c)}px`)),
  ].join(" ");
  const minWidth = checkWidth + cols.reduce((s, c) => s + widthOf(c), 0);

  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: (i) => (rows[i] && noteOf(rows[i]) ? tallRowHeight : rowHeight),
    getItemKey: (i) => rows[i]?.hash ?? i,
    overscan: 12,
    scrollMargin: headerHeight,
  });
  // Row heights change when a torrent gets or loses its note line.
  // biome-ignore lint/correctness/useExhaustiveDependencies: re-measure when the rows change
  useEffect(() => virtualizer.measure(), [rows, virtualizer]);

  // Keep the focused row in view when it changes from the keyboard.
  const focusIndex = focused ? rows.findIndex((r) => r.hash === focused) : -1;
  useEffect(() => {
    if (focusIndex < 0) return;
    virtualizer.scrollToIndex(focusIndex, { align: "auto" });
    // The keyboard was on a row's checkbox: it follows to the new row's
    // (once that row is drawn), as ↑/↓ move through the list.
    const grid = scrollRef.current;
    const was = document.activeElement;
    if (!grid || !focused || !was?.matches("[role=row] [role=checkbox]") || !grid.contains(was))
      return;
    const frame = requestAnimationFrame(() =>
      grid
        .querySelector<HTMLElement>(`[data-hash="${focused}"] [role=checkbox]`)
        ?.focus({ preventScroll: true }),
    );
    return () => cancelAnimationFrame(frame);
  }, [focusIndex, focused, virtualizer]);

  // The list is one stop for Tab: the shown row's checkbox (or the first
  // row drawn, when that one is scrolled away). ↑/↓ move between rows.
  const drawn = virtualizer.getVirtualItems();
  const tabStop =
    focused && drawn.some((v) => rows[v.index]?.hash === focused)
      ? focused
      : rows[drawn[0]?.index ?? 0]?.hash;

  const lastChecked = useRef<string | undefined>(undefined);
  /** A checkbox clicked: tick or untick it, or with Shift the range from the last one. */
  const toggle = (t: Torrent, shift: boolean) => {
    const next = new Set(checked);
    const on = !checked.has(t.hash);
    const a = lastChecked.current ? rows.findIndex((r) => r.hash === lastChecked.current) : -1;
    const b = rows.findIndex((r) => r.hash === t.hash);
    const range = shift && a >= 0 && b >= 0 ? rows.slice(Math.min(a, b), Math.max(a, b) + 1) : [t];
    for (const r of range) {
      if (on) next.add(r.hash);
      else next.delete(r.hash);
    }
    lastChecked.current = t.hash;
    onCheck(next);
  };
  const allSelected = rows.length > 0 && rows.every((r) => checked.has(r.hash));
  const someSelected = !allSelected && rows.some((r) => checked.has(r.hash));

  const startResize = (e: ReactPointerEvent, c: Column) => {
    e.preventDefault();
    e.stopPropagation();
    const startX = e.clientX;
    const start = widthOf(c);
    const el = e.currentTarget as HTMLElement;
    el.setPointerCapture(e.pointerId);
    let w = start;
    const move = (ev: PointerEvent) => {
      w = Math.max(40, Math.min(1200, Math.round(start + ev.clientX - startX)));
      setDrag({ id: c.id, width: w });
    };
    const up = () => {
      el.removeEventListener("pointermove", move);
      el.removeEventListener("pointerup", up);
      setDrag(undefined);
      if (w !== start) onResize(c.id, w);
    };
    el.addEventListener("pointermove", move);
    el.addEventListener("pointerup", up);
  };

  return (
    <div
      ref={scrollRef}
      role="grid"
      aria-label="Torrents"
      aria-rowcount={rows.length + 1}
      aria-multiselectable="true"
      className="relative min-h-0 flex-1 overflow-auto"
      onPointerEnter={() => onHover(true)}
      onPointerLeave={() => onHover(false)}
    >
      <div style={{ minWidth }}>
        {/* header */}
        <div
          role="row"
          aria-rowindex={1}
          className="rule-b sticky top-0 z-[2] grid items-center bg-panel font-semibold text-fg-3"
          style={{ gridTemplateColumns: template, height: headerHeight }}
        >
          <div role="columnheader" className="flex items-center pl-3">
            <Checkbox
              aria-label="Select all"
              checked={allSelected ? true : someSelected ? "indeterminate" : false}
              onCheckedChange={(v) =>
                onCheck(v === true ? new Set(rows.map((r) => r.hash)) : new Set())
              }
            />
          </div>
          {cols.map((c) => {
            const sorted = sort.column === c.id;
            return (
              <div
                key={c.id}
                role="columnheader"
                aria-sort={sorted ? (sort.desc ? "descending" : "ascending") : "none"}
                className="relative flex h-full min-w-0 items-center"
              >
                <button
                  type="button"
                  onClick={() => onSort(c.id)}
                  className={cn(
                    "column-label flex h-full w-full min-w-0 cursor-pointer items-center gap-1 border-0 bg-transparent px-2 font-semibold text-inherit",
                    c.right && "justify-end text-right",
                    sorted && "text-fg",
                  )}
                >
                  <span className="truncate">{c.header}</span>
                  {sorted &&
                    (sort.desc ? (
                      <ChevronDown className="size-3 flex-none" aria-hidden="true" />
                    ) : (
                      <ChevronUp className="size-3 flex-none" aria-hidden="true" />
                    ))}
                </button>
                <div
                  aria-hidden="true"
                  title="Drag to resize; double-click to reset"
                  className="absolute top-0 right-0 flex h-full w-2 cursor-col-resize items-center justify-center after:h-3.5 after:w-px after:bg-border-2 hover:after:bg-accent"
                  onPointerDown={(e) => startResize(e, c)}
                  onDoubleClick={() => onResize(c.id, undefined)}
                />
              </div>
            );
          })}
        </div>

        {rows.length === 0 && empty}
        {/* rows */}
        <div className="relative" style={{ height: virtualizer.getTotalSize() }}>
          {virtualizer.getVirtualItems().map((v) => {
            const t = rows[v.index];
            if (!t) return null;
            const isSel = checked.has(t.hash);
            const isFocused = t.hash === focused;
            return (
              // biome-ignore lint/a11y/useKeyWithClickEvents: the page drives the list from the keyboard (arrows, Space, Enter)
              <div
                key={t.hash}
                role="row"
                aria-rowindex={v.index + 2}
                aria-selected={isSel}
                aria-current={isFocused ? "true" : undefined}
                data-hash={t.hash}
                className={cn(
                  "absolute top-0 left-0 grid w-full cursor-default items-center border-b border-border hover:bg-hover",
                  (isSel || isFocused) && "bg-sel hover:bg-sel",
                  isFocused &&
                    "before:absolute before:inset-y-0 before:left-0 before:w-0.5 before:bg-sel-line",
                )}
                style={{
                  gridTemplateColumns: template,
                  height: v.size,
                  transform: `translateY(${v.start - headerHeight}px)`,
                }}
                onClick={() => onFocus(t.hash)}
                onDoubleClick={() => onOpen(t.hash)}
              >
                {/* biome-ignore lint/a11y/useKeyWithClickEvents: the click only keeps the row click from firing; the checkbox has its own keys */}
                <div
                  role="gridcell"
                  className="flex items-center pl-3"
                  onClick={(e) => e.stopPropagation()}
                >
                  <Checkbox
                    aria-label={`Select ${t.name}`}
                    checked={isSel}
                    tabIndex={t.hash === tabStop ? 0 : -1}
                    onClick={(e) => {
                      // Ours to decide (Shift ticks a range), not the box's.
                      e.preventDefault();
                      toggle(t, e.shiftKey);
                    }}
                  />
                </div>
                {cols.map((c) => (
                  <div
                    key={c.id}
                    role="gridcell"
                    className={cn(
                      "flex h-full min-w-0 items-center gap-1.5 overflow-hidden px-2 whitespace-nowrap",
                      c.right && "justify-end text-right",
                    )}
                  >
                    {c.cell(t)}
                  </div>
                ))}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
