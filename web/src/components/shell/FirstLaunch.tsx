import { useQuery } from "@tanstack/react-query";
import { type ReactNode, useState } from "react";
import { Logo } from "@/components/Logo";
import { useStartWithoutVpn, VpnUpload } from "@/components/settings/VpnSetup";
import { Button } from "@/components/ui/button";
import { useFeed } from "@/hooks/feed";
import { usePreferences } from "@/hooks/preferences";
import { vpnQuery } from "@/hooks/torrents";
import { platform } from "@/platform";

/**
 * The desktop app's first launch: one question, before the page itself.
 * A new install holds every torrent until a VPN is added or starting
 * without one is chosen (`noVpnYet`). "Look around first" answers neither:
 * torrents stay held, the banner says so, and the question comes back the
 * next time the app opens.
 *
 * It takes the page's place instead of covering it, so a file dropped here
 * can't land on the torrent list behind.
 */
export function FirstLaunchGate({ children }: { children: ReactNode }) {
  return platform().firstLaunch ? <Ask>{children}</Ask> : children;
}

function Ask({ children }: { children: ReactNode }) {
  const [closed, setClosed] = useState(false);
  // router.tsx has fetched this already, so the right screen shows at once;
  // the feed then follows a change made anywhere else.
  const { data: vpn } = useQuery(vpnQuery);
  const { transfer } = useFeed();
  const reason = transfer
    ? transfer.vpn === "held" && transfer.vpnHeldReason
    : vpn?.state === "held" && vpn.heldReason;
  if (closed || reason !== "noVpnYet") return children;
  return <FirstLaunch onClose={() => setClosed(true)} />;
}

function FirstLaunch({ onClose }: { onClose: () => void }) {
  usePreferences(); // keeps the theme applied
  const startWithout = useStartWithoutVpn(onClose);
  return (
    <main className="flex h-full flex-col items-center overflow-auto px-4 py-8">
      <div className="my-auto w-full max-w-[520px]">
        <div className="mb-6 flex justify-center">
          <Logo size={36} />
        </div>
        <div className="rounded-lg border border-border-2 bg-panel shadow-pop">
          <div className="p-6">
            <h1 className="m-0 font-display text-[20px] font-semibold tracking-[-0.015em]">
              Add your VPN
            </h1>
            <p className="mt-1.5 mb-5 leading-[1.55] text-fg-2">
              Umbra sends all torrent traffic through your VPN, and stops everything if it drops.
              Add the WireGuard .conf file from your VPN provider. Until you choose, nothing goes
              out.
            </p>
            <VpnUpload onSaved={onClose} />
          </div>
          <div className="flex flex-col gap-3 border-t border-border px-6 py-4 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <div className="text-[13.5px] font-[550]">No VPN?</div>
              <div className="mt-0.5 text-[12.5px] leading-[1.45] text-fg-3">
                Your real IP address will be visible to peers.
              </div>
            </div>
            <Button
              variant="dangerGhost"
              onClick={() => startWithout.mutate()}
              disabled={startWithout.isPending}
            >
              Start without VPN
            </Button>
          </div>
        </div>
        <div className="mt-4 flex justify-center">
          <Button variant="ghost" onClick={onClose}>
            Look around first
          </Button>
        </div>
      </div>
    </main>
  );
}
