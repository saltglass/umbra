import { Link } from "@tanstack/react-router";
import { ArrowDown, ArrowUp, ChevronDown, Search, Settings, Turtle } from "lucide-react";
import { type Ref, useId } from "react";
import { AccountMenu } from "@/components/AccountMenu";
import { Logo } from "@/components/Logo";
import { Kbd } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import type { Transfer } from "@/hooks/feed";
import { useVersion } from "@/hooks/system";
import { useSlowMode } from "@/hooks/torrents";
import { speed } from "@/lib/format";
import { heldWords } from "@/lib/held";
import { cn } from "@/lib/utils";
import { SpeedPopover, VpnPopover } from "./Popovers";

/**
 * The top bar (umbra.css .topbar): logo, the name filter, total speeds
 * (their popover sets the limits), slow mode, the VPN with the
 * address peers see, Settings and the account menu. In a narrow window the
 * filter box gives way first, then the address (its popover has it), then
 * the name beside the logo; nothing wraps or spills.
 */
export function TopBar({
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
  const searchId = useId();
  const slow = useSlowMode();
  const version = useVersion();
  return (
    <header className="rule-b flex h-[52px] flex-none items-center gap-2 min-[1100px]:gap-3.5 bg-[var(--topbar-bg)] pr-3.5">
      <div className="flex flex-none items-center pr-2 pl-4 min-[1100px]:w-[220px] min-[1100px]:pr-0">
        <Link
          to="/"
          className="text-fg no-underline"
          aria-label={`Umbra${version ? ` ${version}` : ""}: the torrent list`}
        >
          <span className="min-[900px]:hidden">
            <Logo wordmark={false} />
          </span>
          <span className="max-[899px]:hidden">
            <Logo note={version} />
          </span>
        </Link>
      </div>
      <div className="relative w-[340px] min-w-[96px]">
        <Search className="absolute top-2 left-2.5 size-4 text-fg-3" aria-hidden="true" />
        <label htmlFor={searchId} className="sr-only">
          Filter torrents by name
        </label>
        <input
          id={searchId}
          ref={searchRef}
          type="search"
          value={query}
          onChange={(e) => onQuery(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              onQuery("");
              e.currentTarget.blur();
            }
          }}
          placeholder="Filter by name"
          className="h-8 w-full rounded-sm border border-border-2 bg-bg pr-[34px] pl-8 text-[13px] text-fg outline-none placeholder:text-fg-3 focus:border-accent focus:shadow-[0_0_0_3px_var(--focus-ring)] [&::-webkit-search-cancel-button]:hidden"
        />
        <Kbd className="absolute top-1.5 right-2">/</Kbd>
      </div>
      <div className="flex-1" />
      <SpeedPopover
        trigger={
          <button
            type="button"
            aria-label={`Speed limits: down ${speed(transfer?.downSpeed, "0 B/s")}, up ${speed(transfer?.upSpeed, "0 B/s")}`}
            className="inline-flex h-8 flex-none cursor-pointer items-center gap-3 whitespace-nowrap rounded-sm border border-transparent bg-transparent px-2.5 font-mono text-[12.5px] font-medium tabular-nums hover:border-border-2 hover:bg-hover"
          >
            <span className="flex items-center gap-[5px] text-down">
              <ArrowDown className="size-3.5" aria-hidden="true" />
              {speed(transfer?.downSpeed, "0 B/s")}
            </span>
            <span className="flex items-center gap-[5px] text-up">
              <ArrowUp className="size-3.5" aria-hidden="true" />
              {speed(transfer?.upSpeed, "0 B/s")}
            </span>
            <ChevronDown className="size-3.5 text-fg-3 max-[899px]:hidden" aria-hidden="true" />
          </button>
        }
      />
      <div
        className="flex flex-none items-center gap-2"
        title="Slow mode (alternative speed limits)"
      >
        <Turtle className="size-4 text-fg-2" aria-hidden="true" />
        <Switch
          aria-label="Slow mode"
          checked={transfer?.slowMode ?? false}
          disabled={!slow.ready}
          onCheckedChange={slow.set}
        />
      </div>
      <span className="h-5 w-px flex-none bg-border-2 max-[899px]:hidden" />
      <VpnPopover trigger={<VpnIndicator transfer={transfer} />} />
      <Button variant="ghost" size="icon" className="flex-none" asChild>
        <Link to="/settings/downloads" aria-label="Settings">
          <Settings aria-hidden="true" />
        </Link>
      </Button>
      <AccountMenu />
    </header>
  );
}

const vpnLooks = {
  connected: {
    box: "border-ok/35",
    dot: "bg-ok shadow-[0_0_0_3px_var(--ok-bg)]",
    label: "VPN",
  },
  connecting: {
    box: "border-warn/40 text-warn",
    dot: "bg-warn shadow-[0_0_0_3px_var(--warn-bg)]",
    label: "VPN connecting…",
  },
  down: {
    box: "border-bad/45 bg-bad-bg text-bad",
    dot: "bg-bad shadow-[0_0_0_3px_var(--bad-bg)]",
    label: "VPN down",
  },
  held: {
    box: "border-bad/45 bg-bad-bg text-bad",
    dot: "bg-bad shadow-[0_0_0_3px_var(--bad-bg)]",
    label: "Held: VPN removed",
  },
  none: { box: "text-fg-3", dot: "bg-fg-3", label: "No VPN" },
} as const;

/**
 * The VPN's state and, when connected, the address peers see; a button for
 * its popover (extra props come from the popover's trigger). `compact` (the
 * phone's) drops the word "VPN" while connected, leaving the dot and IP.
 */
export function VpnIndicator({
  transfer,
  compact,
  ...props
}: { transfer?: Transfer; compact?: boolean } & React.ComponentProps<"button">) {
  const state = transfer?.vpn ?? "none";
  const look =
    state === "held"
      ? { ...vpnLooks.held, label: heldWords(transfer?.vpnHeldReason).title }
      : vpnLooks[state];
  const ip = state === "connected" ? transfer?.vpnIp : undefined;
  return (
    <button
      type="button"
      aria-label={`VPN: ${look.label}${ip ? `, peers see ${ip}` : ""}`}
      {...props}
      className={cn(
        "inline-flex flex-none cursor-pointer items-center gap-2 rounded-full border border-border-2 bg-panel-2 pr-[11px] pl-2.5 text-[12.5px] font-medium whitespace-nowrap",
        compact ? "h-8" : "h-[30px]",
        look.box,
      )}
    >
      <span className={cn("size-2 flex-none rounded-full", look.dot)} aria-hidden="true" />
      {!(compact && ip) && <span>{look.label}</span>}
      {ip && (
        <span
          className={cn(
            "max-w-[16ch] truncate font-mono text-xs",
            !compact && "max-[999px]:hidden",
          )}
        >
          {ip}
        </span>
      )}
    </button>
  );
}
