import {
  ArrowDown,
  ArrowUp,
  CircleAlert,
  Clock,
  Folder,
  Globe,
  Layers,
  type LucideIcon,
  PanelLeftClose,
  PanelLeftOpen,
  Pause,
  Tag,
} from "lucide-react";
import {
  type Counts,
  type Filter,
  filterKey,
  type StatusFilter,
  sortedKeys,
  statusFilters,
} from "@/lib/torrents";
import { cn } from "@/lib/utils";

/**
 * The filters (umbra.css .sidebar, .nav): status, then each category, tag
 * and tracker, with counts. Collapsed, it shrinks to a strip of status
 * icons.
 */
const statusIcons: Record<StatusFilter, LucideIcon> = {
  all: Layers,
  downloading: ArrowDown,
  seeding: ArrowUp,
  paused: Pause,
  queued: Clock,
  errors: CircleAlert,
};

export function Sidebar({
  counts,
  filter,
  onFilter,
  collapsed,
  onCollapse,
}: {
  counts: Counts;
  filter: Filter;
  onFilter: (f: Filter) => void;
  collapsed: boolean;
  onCollapse: (collapsed: boolean) => void;
}) {
  const active = filterKey(filter);
  if (collapsed) {
    return (
      <nav
        aria-label="Filters"
        className="flex w-12 flex-none flex-col items-center gap-0.5 border-r border-border bg-[var(--sidebar-bg)] py-2.5"
      >
        {statusFilters.map((s) => {
          const Icon = statusIcons[s.id];
          return (
            <button
              key={s.id}
              type="button"
              aria-label={`${s.label} (${counts.status[s.id]})`}
              aria-current={active === s.id ? "true" : undefined}
              title={`${s.label} (${counts.status[s.id]})`}
              onClick={() => onFilter({ kind: "status", status: s.id })}
              className={cn(
                "flex size-[30px] cursor-pointer items-center justify-center rounded-sm border-0 bg-transparent text-fg-2 hover:bg-hover hover:text-fg",
                active === s.id && "bg-sel text-accent-text",
                s.id === "errors" && counts.status.errors > 0 && "text-bad",
              )}
            >
              <Icon className="size-4" aria-hidden="true" />
            </button>
          );
        })}
        <button
          type="button"
          aria-label="Expand sidebar"
          title="Expand sidebar"
          onClick={() => onCollapse(false)}
          className="mt-auto flex size-[30px] cursor-pointer items-center justify-center rounded-sm border-0 bg-transparent text-fg-3 hover:bg-hover hover:text-fg"
        >
          <PanelLeftOpen className="size-4" aria-hidden="true" />
        </button>
      </nav>
    );
  }

  const group = (
    title: string,
    kind: "category" | "tag" | "tracker",
    m: Map<string, number>,
    Icon: LucideIcon,
  ) =>
    m.size > 0 && (
      <>
        <h2 className="section-title m-0 px-2.5 pt-3 pb-[5px]">{title}</h2>
        {sortedKeys(m).map((k) => (
          <NavItem
            key={k}
            icon={Icon}
            label={k}
            count={m.get(k) ?? 0}
            active={active === `${kind}:${k}`}
            onClick={() => onFilter({ kind, value: k })}
          />
        ))}
      </>
    );

  return (
    <nav
      aria-label="Filters"
      className="flex w-[220px] flex-none flex-col gap-0.5 overflow-y-auto border-r border-border bg-[var(--sidebar-bg)] px-2 py-2.5"
    >
      <h2 className="section-title m-0 px-2.5 pt-1 pb-[5px]">Status</h2>
      {statusFilters.map((s) => (
        <NavItem
          key={s.id}
          icon={statusIcons[s.id]}
          label={s.label}
          count={counts.status[s.id]}
          active={active === s.id}
          error={s.id === "errors" && counts.status.errors > 0}
          onClick={() => onFilter({ kind: "status", status: s.id })}
        />
      ))}
      {group("Categories", "category", counts.categories, Folder)}
      {group("Tags", "tag", counts.tags, Tag)}
      {/* One tracker for everything filters nothing: shown from two on. */}
      {counts.trackers.size > 1 && group("Trackers", "tracker", counts.trackers, Globe)}
      <div className="mt-auto pt-2">
        <NavItem
          icon={PanelLeftClose}
          label="Collapse sidebar"
          subtle
          onClick={() => onCollapse(true)}
        />
      </div>
    </nav>
  );
}

function NavItem({
  icon: Icon,
  label,
  count,
  active,
  error,
  subtle,
  onClick,
}: {
  icon: LucideIcon;
  label: string;
  count?: number;
  active?: boolean;
  error?: boolean;
  subtle?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-current={active ? "true" : undefined}
      className={cn(
        "flex h-[30px] w-full flex-none cursor-pointer items-center gap-[9px] rounded-sm border-0 border-b border-[var(--nav-rule)] bg-transparent px-2.5 text-left font-medium text-fg-2 hover:bg-hover hover:text-fg",
        // The chosen filter: a tinted row with an edge (Classic), or the
        // accent's text in bold (Paper); tokens.css → --nav-*.
        active &&
          "bg-[var(--nav-active-bg)] font-semibold text-[var(--nav-active-fg)] shadow-[inset_2px_0_0_var(--nav-active-edge)] hover:text-[var(--nav-active-fg)] [&>svg]:text-accent-text",
        error && "text-bad",
        subtle && "text-fg-3",
      )}
    >
      <Icon className="size-4 flex-none" aria-hidden="true" />
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {count != null && (
        <span
          className={cn(
            "font-mono text-xs text-fg-3 tabular-nums",
            active && "text-fg-2",
            error && "rounded-full bg-bad-bg px-[7px] font-semibold text-bad",
          )}
        >
          {count.toLocaleString()}
        </span>
      )}
    </button>
  );
}
