import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { makeRouter } from "@/router";
import { choosePlatform, platform } from ".";

// The whole page, opened as a browser would (`via: "session"`) and as the
// desktop app's window does (`via: "launch"`).

const signedOut = {
  setupRequired: true,
  authenticated: false,
  localLoginEnabled: true,
  ssoEnabled: false,
};
const inBrowser = {
  ...signedOut,
  setupRequired: false,
  authenticated: true,
  via: "session",
  user: { id: 1, username: "dan", hasPassword: true, ssoLinked: false },
} as const;
const inApp = { ...signedOut, setupRequired: false, authenticated: true, via: "launch" } as const;

const held = (heldReason: string) => ({
  state: "held",
  heldReason,
  configured: false,
  saved: [],
  failover: { enabled: false, minutes: 5 },
});
const noVpn = { ...held(""), state: "none", heldReason: undefined };

function open(path: string, state: object, vpn: object, more: Record<string, unknown> = {}) {
  const calls: string[] = [];
  const replies: Record<string, unknown> = {
    "GET /auth/state": state,
    "GET /vpn": vpn,
    "GET /me/preferences": {},
    ...more,
  };
  vi.stubGlobal("fetch", async (req: Request) => {
    const key = `${req.method} ${new URL(req.url).pathname.replace(/^\/api\/v1/, "")}`;
    calls.push(key);
    if (!(key in replies)) return Response.json({ code: "x", message: "no" }, { status: 404 });
    const reply = replies[key];
    if (reply instanceof Response) return reply.clone();
    return reply === null ? new Response(null, { status: 204 }) : Response.json(reply);
  });
  // The live feed: opened, and silent.
  vi.stubGlobal(
    "EventSource",
    class {
      addEventListener() {}
      close() {}
    },
  );
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = makeRouter(qc, createMemoryHistory({ initialEntries: [path] }));
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { calls, router };
}

afterEach(() => vi.unstubAllGlobals());

describe("choosing the platform", () => {
  it("is a browser unless the app's own window is asking", () => {
    expect(platform().signIn).toBe(true);
    for (const via of ["session", "apiKey", "bypass"] as const) {
      choosePlatform({ ...inApp, via });
      expect(platform().signIn).toBe(true);
    }
    choosePlatform(inApp);
    expect(platform().signIn).toBe(false);
  });

  it("stays the app when its session ends", () => {
    choosePlatform(inApp);
    choosePlatform(signedOut);
    expect(platform().signIn).toBe(false);
  });
});

describe("signing in", () => {
  it("keeps Security and Sign out in a browser", async () => {
    open("/settings/vpn", inBrowser, noVpn);
    expect(await screen.findByRole("link", { name: "Security" })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Account menu" }));
    expect(await screen.findByRole("menuitem", { name: "Sign out" })).toBeInTheDocument();
    expect(screen.getByText("dan")).toBeInTheDocument();
  });

  it("has neither in the app, and keeps the theme choice", async () => {
    open("/settings/vpn", inApp, noVpn);
    expect(await screen.findByRole("link", { name: "Appearance" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Security" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Theme" }));
    expect(await screen.findByRole("menuitemradio", { name: "Dark" })).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Sign out" })).toBeNull();
    expect(screen.queryByText(/Signed in/)).toBeNull();
  });

  it("opens Downloads when the app is sent to Security", async () => {
    const { router } = open("/settings/security", inApp, noVpn);
    await waitFor(() => expect(router.state.location.pathname).toBe("/settings/downloads"));
  });

  it("says Umbra is restarting, never a sign-in form, when the app's session ends", async () => {
    choosePlatform(inApp);
    open("/", signedOut, noVpn);
    expect(await screen.findByText("Umbra is restarting…")).toBeInTheDocument();
    expect(screen.queryByLabelText("Password")).toBeNull();
  });
});

describe("the first launch", () => {
  const title = { name: "Add your VPN" };

  it("asks in the app, in place of the page", async () => {
    open("/settings/vpn", inApp, held("noVpnYet"));
    expect(await screen.findByRole("heading", title)).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "Settings" })).toBeNull();
  });

  it.each([
    ["a browser", inBrowser, held("noVpnYet")],
    ["the app, when the VPN was removed", inApp, held("vpnRemoved")],
    ["the app, when the VPN can't be used", inApp, held("vpnUnusable")],
    ["the app, when nothing is held", inApp, noVpn],
  ])("doesn't ask in %s", async (_, state, vpn) => {
    open("/settings/vpn", state, vpn);
    expect(await screen.findByRole("navigation", { name: "Settings" })).toBeInTheDocument();
    expect(screen.queryByRole("heading", title)).toBeNull();
  });

  it("saves a dropped .conf and opens the page", async () => {
    const { calls } = open("/settings/vpn", inApp, held("noVpnYet"), {
      "POST /vpn/configs": { id: "a", name: "Amsterdam", inUse: true },
    });
    const file = new File(["[Interface]"], "a.conf");
    file.text = async () => "[Interface]"; // jsdom's File can't be read
    fireEvent.drop(await screen.findByRole("button", { name: /Drop your .conf here/ }), {
      dataTransfer: { files: [file] },
    });
    expect(await screen.findByRole("navigation", { name: "Settings" })).toBeInTheDocument();
    expect(calls).toContain("POST /vpn/configs");
    expect(calls).not.toContain("POST /vpn/start-without");
  });

  it("stays, saying why, when the .conf is no good", async () => {
    open("/settings/vpn", inApp, held("noVpnYet"), {
      "POST /vpn/configs": Response.json(
        { code: "invalid", message: "no", fields: { config: "That isn't a WireGuard config." } },
        { status: 422 },
      ),
    });
    const file = new File(["x"], "a.conf");
    file.text = async () => "x";
    fireEvent.drop(await screen.findByRole("button", { name: /Drop your .conf here/ }), {
      dataTransfer: { files: [file] },
    });
    expect(await screen.findByText("That isn't a WireGuard config.")).toBeInTheDocument();
    expect(screen.getByRole("heading", title)).toBeInTheDocument();
  });

  it("starts without a VPN only when asked to, after saying what that shows", async () => {
    const { calls } = open("/settings/vpn", inApp, held("noVpnYet"), {
      "POST /vpn/start-without": null,
    });
    const start = await screen.findByRole("button", { name: "Start without VPN" });
    expect(screen.getByText("Your real IP address will be visible to peers.")).toBeInTheDocument();
    expect(calls).not.toContain("POST /vpn/start-without");
    await userEvent.click(start);
    expect(await screen.findByRole("navigation", { name: "Settings" })).toBeInTheDocument();
    expect(calls).toContain("POST /vpn/start-without");
  });

  it("can be closed without choosing, which changes nothing", async () => {
    const { calls } = open("/settings/vpn", inApp, held("noVpnYet"));
    await userEvent.click(await screen.findByRole("button", { name: "Look around first" }));
    expect(await screen.findByRole("navigation", { name: "Settings" })).toBeInTheDocument();
    expect(calls.filter((c) => !c.startsWith("GET "))).toEqual([]);
  });
});
