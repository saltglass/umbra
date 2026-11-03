import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { api } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Banner } from "@/components/ui/notice";
import type { Transfer } from "@/hooks/feed";
import { bytes } from "@/lib/format";

/**
 * Problems affecting everything, under the top bar: the engine unable to
 * run (another program has its port, say), the VPN down or held (every
 * torrent is stopped), and the disk nearly full: below the level set
 * in Settings → Downloads (Dan, 2026-10-29), where downloads that would go
 * below it also wait, each showing "Waiting for disk space" (M4).
 */
export function Banners({
  transfer,
  onFreeUpSpace,
}: {
  transfer?: Transfer;
  onFreeUpSpace: () => void;
}) {
  const qc = useQueryClient();
  const vpn = transfer?.vpn;
  const problem = transfer?.engineProblem;
  if (problem) {
    return (
      <Banner tone="bad">
        <span className="min-w-0 flex-1 break-words">
          Every torrent is stopped: {problem.message}
        </span>
        {problem.portBusy ? (
          <Button asChild>
            <Link to="/settings/connection">Change the port</Link>
          </Button>
        ) : (
          <Button variant="ghost" className="text-inherit" asChild>
            <Link to="/system/logs">Logs</Link>
          </Button>
        )}
      </Banner>
    );
  }
  if (vpn === "down" || vpn === "held") {
    return (
      <Banner tone="bad">
        <span className="min-w-0 flex-1">
          {vpn === "held"
            ? "The VPN was removed: all torrents are stopped until you choose to start without it."
            : "VPN is down: all torrents are stopped until it reconnects."}
        </span>
        <Button
          onClick={async () => {
            await api.GET("/vpn", { params: { query: { refresh: true } } });
            void qc.invalidateQueries({ queryKey: ["vpn"] });
          }}
        >
          Check again
        </Button>
        <Button variant="ghost" className="text-inherit" asChild>
          <Link to="/settings/vpn">VPN settings</Link>
        </Button>
      </Banner>
    );
  }
  const free = transfer?.freeSpace;
  const low = transfer?.lowSpace ?? 0;
  if (free != null && free >= 0 && low > 0 && free < low) {
    return (
      <Banner tone="warn">
        <span className="min-w-0 flex-1">Disk almost full: {bytes(free)} free.</span>
        <Button onClick={onFreeUpSpace}>Free up space</Button>
      </Banner>
    );
  }
  return null;
}
