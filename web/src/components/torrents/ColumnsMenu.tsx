import { ChevronDown, ChevronUp, Columns3, GripVertical } from "lucide-react";
import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import type { ColumnId } from "@/lib/torrents";
import { cn } from "@/lib/utils";
import { columnById, columns } from "./columns";
import type { VisibleColumn } from "./TorrentTable";

/**
 * Columns (the design's Columns popover): tick a column to show it, drag
 * one (or press Alt+↑/↓ on it, or its arrows) to move it. Shown columns
 * come first, in their order; the rest follow, in the default order. Name
 * is always shown. "Reset" brings back the default columns and widths.
 */
export function ColumnsMenu({
  visible,
  onChange,
}: {
  visible: VisibleColumn[];
  /** undefined: back to the defaults. */
  onChange: (cols: VisibleColumn[] | undefined) => void;
}) {
  const shown = new Map(visible.map((v) => [v.id, v]));
  const order: ColumnId[] = [
    ...visible.map((v) => v.id),
    ...columns.map((c) => c.id).filter((id) => !shown.has(id)),
  ];
  const [dragging, setDragging] = useState<ColumnId>();

  const toggle = (id: ColumnId, on: boolean) =>
    onChange(
      on
        ? order.filter((x) => shown.has(x) || x === id).map((x) => shown.get(x) ?? { id: x })
        : visible.filter((v) => v.id !== id),
    );

  /** Moves a shown column to before the column at index `to` (of order). */
  const move = (id: ColumnId, to: number) => {
    if (!shown.has(id)) return;
    const rest = visible.filter((v) => v.id !== id);
    const target = order[to];
    let at = target ? rest.findIndex((v) => v.id === target) : rest.length;
    if (at < 0) at = rest.length;
    const col = shown.get(id);
    if (col) rest.splice(at, 0, col);
    onChange(rest);
  };
  const step = (id: ColumnId, dir: -1 | 1) => {
    const i = visible.findIndex((v) => v.id === id);
    const j = i + dir;
    if (i < 0 || j < 0 || j >= visible.length) return;
    const next = [...visible];
    [next[i], next[j]] = [next[j] as VisibleColumn, next[i] as VisibleColumn];
    onChange(next);
  };

  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button>
          <Columns3 aria-hidden="true" />
          Columns
          <ChevronDown className="!size-3.5 text-fg-3" aria-hidden="true" />
        </Button>
      </PopoverTrigger>
      <PopoverContent className="w-[260px] p-1.5">
        <ul
          className="m-0 flex max-h-[min(70vh,560px)] list-none flex-col overflow-y-auto p-0"
          aria-label="Columns"
        >
          {order.map((id, i) => {
            const c = columnById.get(id);
            if (!c) return null;
            const on = shown.has(id);
            const locked = id === "name";
            const boxId = `col-${id}`;
            return (
              <li
                key={id}
                draggable={on}
                onDragStart={(e) => {
                  setDragging(id);
                  e.dataTransfer.effectAllowed = "move";
                }}
                onDragEnd={() => setDragging(undefined)}
                onDragOver={(e) => {
                  if (dragging && on) e.preventDefault();
                }}
                onDrop={(e) => {
                  e.preventDefault();
                  if (dragging) move(dragging, i);
                  setDragging(undefined);
                }}
                onKeyDown={(e) => {
                  if (e.altKey && (e.key === "ArrowUp" || e.key === "ArrowDown")) {
                    e.preventDefault();
                    step(id, e.key === "ArrowUp" ? -1 : 1);
                  }
                }}
                className={cn(
                  "group flex h-[30px] items-center gap-2 rounded-sm px-1.5 hover:bg-hover",
                  dragging === id && "opacity-50",
                  !on && "text-fg-2",
                )}
              >
                <GripVertical
                  className={cn("size-3.5 flex-none text-fg-3", on ? "cursor-grab" : "invisible")}
                  aria-hidden="true"
                />
                <Checkbox
                  id={boxId}
                  checked={on}
                  disabled={locked}
                  onCheckedChange={(v) => toggle(id, v === true)}
                />
                <label
                  htmlFor={boxId}
                  className={cn("min-w-0 flex-1 truncate", locked && "text-fg-3")}
                >
                  {c.menuLabel ?? c.header}
                </label>
                {on && (
                  <span className="hidden gap-0.5 group-focus-within:flex group-hover:flex">
                    <button
                      type="button"
                      aria-label={`Move ${c.menuLabel ?? c.header} up`}
                      onClick={() => step(id, -1)}
                      className="flex size-5 cursor-pointer items-center justify-center rounded border-0 bg-transparent text-fg-3 hover:text-fg"
                    >
                      <ChevronUp className="size-3.5" aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      aria-label={`Move ${c.menuLabel ?? c.header} down`}
                      onClick={() => step(id, 1)}
                      className="flex size-5 cursor-pointer items-center justify-center rounded border-0 bg-transparent text-fg-3 hover:text-fg"
                    >
                      <ChevronDown className="size-3.5" aria-hidden="true" />
                    </button>
                  </span>
                )}
              </li>
            );
          })}
        </ul>
        <div className="mt-1 border-t border-border px-1.5 pt-1.5">
          <Button
            variant="ghost"
            className="h-7 w-full justify-start text-xs"
            onClick={() => onChange(undefined)}
          >
            Reset to the default columns
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  );
}
