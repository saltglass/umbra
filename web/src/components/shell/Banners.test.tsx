import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { Transfer } from "@/hooks/feed";
import { Banners } from "./Banners";

const base: Transfer = {
  downSpeed: 0,
  upSpeed: 0,
  downLimit: 0,
  upLimit: 0,
  slowMode: false,
  sessionDownloaded: 0,
  sessionUploaded: 0,
  freeSpace: 100 << 30,
  lowSpace: 5 << 30,
  incoming: false,
  dhtNodes: 0,
  vpn: "none",
};

function show(transfer: Transfer) {
  const root = createRootRoute({
    component: () => <Banners transfer={transfer} onFreeUpSpace={() => {}} />,
  });
  const router = createRouter({ routeTree: root, history: createMemoryHistory() });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("Banners", () => {
  it("says the engine can't run, not that the VPN is down, when its port is taken", async () => {
    show({
      ...base,
      engineProblem: {
        message: "the engine can't listen on TCP port 6881 (is something else using it?)",
        portBusy: true,
      },
    });
    expect(await screen.findByText(/Every torrent is stopped: .*TCP port 6881/)).toBeTruthy();
    expect(screen.getByRole("link", { name: "Change the port" }).getAttribute("href")).toBe(
      "/settings/connection",
    );
    expect(screen.queryByText(/VPN is down/)).toBeNull();
  });

  it("points other engine problems at the logs", async () => {
    show({ ...base, engineProblem: { message: "another Umbra has it open", portBusy: false } });
    expect(await screen.findByRole("link", { name: "Logs" })).toBeTruthy();
  });

  it("says the VPN was removed when that is why torrents are held", async () => {
    show({ ...base, vpn: "held", vpnHeldReason: "vpnRemoved" });
    expect(await screen.findByText(/^The VPN was removed: /)).toBeTruthy();
  });

  it("keeps the old wording for a hold from an older server (no reason sent)", async () => {
    show({ ...base, vpn: "held" });
    expect(await screen.findByText(/^The VPN was removed: /)).toBeTruthy();
  });

  it("never says the VPN was removed on a new install with none set up yet", async () => {
    show({ ...base, vpn: "held", vpnHeldReason: "noVpnYet" });
    expect(
      await screen.findByText(
        "No VPN is set up yet: all torrents are stopped until you add one or choose to start without it.",
      ),
    ).toBeTruthy();
    expect(screen.queryByText(/removed/)).toBeNull();
    expect(screen.getByRole("link", { name: "VPN settings" })).toBeTruthy();
  });

  it("says the saved VPN can't be used, not that it was removed", async () => {
    show({ ...base, vpn: "held", vpnHeldReason: "vpnUnusable" });
    expect(
      await screen.findByText(
        "The saved VPN can't be used: all torrents are stopped until you fix or replace it.",
      ),
    ).toBeTruthy();
    expect(screen.queryByText(/removed/)).toBeNull();
  });

  it("warns of the VPN down when that's the trouble", async () => {
    show({ ...base, vpn: "down" });
    expect(await screen.findByText(/VPN is down/)).toBeTruthy();
  });
});
