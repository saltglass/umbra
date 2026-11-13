import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Transfer } from "@/hooks/feed";
import { VpnPopover } from "./Popovers";
import { VpnIndicator } from "./TopBar";

// The top bar's VPN pill and its popover while torrents are held: a new
// install held until a VPN is set up (UMBRA_HOLD_UNTIL_VPN, the Mac app)
// must never be told its VPN "was removed".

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
  vpn: "held",
};

afterEach(() => vi.unstubAllGlobals());

describe("the VPN pill", () => {
  it("says 'no VPN yet' for a new install held until a VPN", () => {
    render(<VpnIndicator transfer={{ ...base, vpnHeldReason: "noVpnYet" }} />);
    expect(screen.getByRole("button", { name: "VPN: Held: no VPN yet" })).toBeTruthy();
  });

  it("says the VPN can't be used when a saved one is unusable", () => {
    render(<VpnIndicator transfer={{ ...base, vpnHeldReason: "vpnUnusable" }} />);
    expect(screen.getByRole("button", { name: "VPN: Held: VPN can't be used" })).toBeTruthy();
  });

  it("says 'VPN removed' when it was, and when an older server sends no reason", () => {
    const { unmount } = render(
      <VpnIndicator transfer={{ ...base, vpnHeldReason: "vpnRemoved" }} />,
    );
    expect(screen.getByRole("button", { name: "VPN: Held: VPN removed" })).toBeTruthy();
    unmount();
    render(<VpnIndicator transfer={base} />);
    expect(screen.getByRole("button", { name: "VPN: Held: VPN removed" })).toBeTruthy();
  });
});

describe("the VPN popover", () => {
  function showWith(vpn: unknown) {
    vi.stubGlobal(
      "fetch",
      async () =>
        new Response(JSON.stringify(vpn), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
    );
    const root = createRootRoute({
      component: () => <VpnPopover trigger={<button type="button">VPN</button>} />,
    });
    const router = createRouter({ routeTree: root, history: createMemoryHistory() });
    render(
      <QueryClientProvider client={new QueryClient()}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
  }

  it("offers adding a VPN or starting without, in words true for a new install", async () => {
    showWith({ state: "held", heldReason: "noVpnYet", configured: false, saved: [] });
    await userEvent.setup().click(await screen.findByRole("button", { name: "VPN" }));
    expect(await screen.findByText("Held: no VPN yet")).toBeTruthy();
    expect(
      screen.getByText(
        "No VPN is set up yet, so torrents are held and nothing has gone out to the network. Add a VPN config, or start without one.",
      ),
    ).toBeTruthy();
    expect(screen.queryByText(/removed/)).toBeNull();
    expect(screen.getByRole("link", { name: "Upload a config" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Start without VPN" })).toBeTruthy();
  });

  it("points an unusable VPN at its settings, with no Start without VPN (it would do nothing)", async () => {
    showWith({
      state: "held",
      heldReason: "vpnUnusable",
      configured: true,
      problem: "its config can't be read",
      saved: [],
    });
    await userEvent.setup().click(await screen.findByRole("button", { name: "VPN" }));
    expect(await screen.findByText("Held: VPN can't be used")).toBeTruthy();
    expect(screen.getByText(/The saved VPN can't be used/)).toBeTruthy();
    expect(screen.getByRole("link", { name: "VPN settings" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Start without VPN" })).toBeNull();
    expect(screen.queryByText(/removed/)).toBeNull();
  });

  it("still says the VPN was removed when it was", async () => {
    showWith({ state: "held", heldReason: "vpnRemoved", configured: false, saved: [] });
    await userEvent.setup().click(await screen.findByRole("button", { name: "VPN" }));
    expect(await screen.findByText("Held: VPN removed")).toBeTruthy();
    expect(screen.getByText(/The VPN config was removed/)).toBeTruthy();
  });
});
