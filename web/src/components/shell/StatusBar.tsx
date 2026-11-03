import { ArrowDown, ArrowUp, HardDrive, Network } from "lucide-react";
import { Dot } from "@/components/ui/badge";
import type { Transfer } from "@/hooks/feed";
import { bytes, dash } from "@/lib/format";

/**
 * The status bar (umbra.css .statusbar): free disk space, whether peers
 * can connect in (inferred from peers that did, never from an outside
 * checker; docs/ui-plan.md), DHT nodes, and this session's totals.
 */
export function StatusBar({ transfer }: { transfer?: Transfer }) {
  const t = transfer;
  return (
    <footer className="flex h-7 flex-none items-center gap-[18px] overflow-hidden border-t border-border bg-panel px-3.5 text-xs whitespace-nowrap text-fg-2 tabular-nums">
      <span className="inline-flex items-center gap-1.5">
        <HardDrive className="size-3.5" aria-hidden="true" />
        {t?.freeSpace != null && t.freeSpace >= 0 ? (
          <>
            <span className="font-mono">{bytes(t.freeSpace)}</span> free
          </>
        ) : (
          dash
        )}
      </span>
      <span className="inline-flex items-center gap-1.5">
        <Dot tone={t?.incoming ? "ok" : "none"} />
        {t?.incoming ? "Incoming connections: working" : "No incoming connections yet"}
      </span>
      <span className="inline-flex items-center gap-1.5">
        <Network className="size-3.5" aria-hidden="true" />
        DHT: {t ? <span className="font-mono">{t.dhtNodes.toLocaleString()}</span> : dash}{" "}
        {t ? "nodes" : ""}
      </span>
      <span className="flex-1" />
      <span className="inline-flex items-center gap-1.5">
        Session
        <ArrowDown className="size-3.5 text-down" aria-hidden="true" />
        <span className="font-mono">{bytes(t?.sessionDownloaded ?? 0)}</span>
        <ArrowUp className="size-3.5 text-up" aria-hidden="true" />
        <span className="font-mono">{bytes(t?.sessionUploaded ?? 0)}</span>
      </span>
    </footer>
  );
}
