import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { makeRouter } from "@/router";

type Reply = { status: number; body?: unknown };

/** Answers API calls from a table keyed by "METHOD /path", and records them. */
function fakeServer(routes: Record<string, Reply | (() => Reply)>) {
  const calls: { key: string; body: unknown }[] = [];
  vi.stubGlobal("fetch", async (req: Request) => {
    const url = new URL(req.url);
    const key = `${req.method} ${url.pathname.replace(/^\/api\/v1/, "")}`;
    const text = await req.text();
    calls.push({ key, body: text ? JSON.parse(text) : undefined });
    const r = routes[key];
    const reply =
      typeof r === "function" ? r() : (r ?? { status: 404, body: { code: "x", message: "no" } });
    return new Response(reply.body === undefined ? null : JSON.stringify(reply.body), {
      status: reply.status,
      headers: { "Content-Type": "application/json" },
    });
  });
  return calls;
}

function renderAt(path: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = makeRouter(qc, createMemoryHistory({ initialEntries: [path] }));
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return router;
}

afterEach(() => vi.unstubAllGlobals());

describe("LoginPage", () => {
  it("sends a signed-out visitor to sign in, then back where they were going", async () => {
    let signedIn = false;
    const calls = fakeServer({
      "GET /auth/state": () => ({
        status: 200,
        body: { setupRequired: false, authenticated: signedIn, localLoginEnabled: true },
      }),
      "POST /auth/login": () => {
        signedIn = true;
        return { status: 204 };
      },
      "GET /me/preferences": { status: 200, body: {} },
    });
    const router = renderAt("/");

    await screen.findByRole("heading", { name: "Sign in" });
    await userEvent.type(screen.getByLabelText("Username"), "dan");
    await userEvent.type(screen.getByLabelText("Password"), "a-good-password");
    await userEvent.click(screen.getByRole("button", { name: "Sign in" }));

    // Back on the torrent list.
    await screen.findByRole("grid", { name: "Torrents" });
    expect(router.state.location.pathname).toBe("/");
    expect(calls.find((c) => c.key === "POST /auth/login")?.body).toEqual({
      username: "dan",
      password: "a-good-password",
    });
  });

  it("shows the server's message for a wrong password", async () => {
    fakeServer({
      "GET /auth/state": {
        status: 200,
        body: { setupRequired: false, authenticated: false, localLoginEnabled: true },
      },
      "POST /auth/login": {
        status: 401,
        body: { code: "invalid_credentials", message: "Wrong username or password." },
      },
    });
    renderAt("/login");
    await userEvent.type(await screen.findByLabelText("Username"), "dan");
    await userEvent.type(screen.getByLabelText("Password"), "nope-nope");
    await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Wrong username or password.");
  });

  it("creates the first account, checking the two passwords match", async () => {
    const calls = fakeServer({
      "GET /auth/state": {
        status: 200,
        body: { setupRequired: true, authenticated: false, localLoginEnabled: true },
      },
      "POST /auth/setup": { status: 204 },
    });
    renderAt("/login");
    await screen.findByRole("heading", { name: "Create your account" });
    await userEvent.type(screen.getByLabelText("Username"), "dan");
    await userEvent.type(screen.getByLabelText("Password"), "a-good-password");
    await userEvent.type(screen.getByLabelText("Password again"), "a-different-one");
    await userEvent.click(screen.getByRole("button", { name: "Create account" }));
    expect(await screen.findByText("The two passwords don't match.")).toBeInTheDocument();
    expect(calls.some((c) => c.key === "POST /auth/setup")).toBe(false);
  });
});

describe("single sign-on on the sign-in page", () => {
  const state = (over: object) => ({
    status: 200,
    body: { setupRequired: false, authenticated: false, localLoginEnabled: true, ...over },
  });

  it("offers it beside the password form when it's on", async () => {
    fakeServer({ "GET /auth/state": state({ ssoEnabled: true }) });
    renderAt("/login");
    const link = await screen.findByRole("link", { name: "Sign in with single sign-on" });
    expect(link).toHaveAttribute("href", "/api/v1/auth/sso/start");
    expect(screen.getByLabelText("Password")).toBeInTheDocument();
  });

  it("offers nothing when it's off", async () => {
    fakeServer({ "GET /auth/state": state({ ssoEnabled: false }) });
    renderAt("/login");
    await screen.findByLabelText("Password");
    expect(screen.queryByRole("link", { name: /single sign-on/ })).toBeNull();
  });

  it("is the only way in when password sign-in is off", async () => {
    fakeServer({ "GET /auth/state": state({ ssoEnabled: true, localLoginEnabled: false }) });
    renderAt("/login");
    await screen.findByRole("link", { name: "Sign in with single sign-on" });
    expect(screen.queryByLabelText("Password")).toBeNull();
  });

  it("says why the provider's answer didn't sign anyone in", async () => {
    fakeServer({ "GET /auth/state": state({ ssoEnabled: true }) });
    renderAt("/login?sso=not_linked");
    expect(await screen.findByRole("alert")).toHaveTextContent("isn't linked to an Umbra account");
  });

  it("says so when single sign-on was turned off meanwhile", async () => {
    fakeServer({ "GET /auth/state": state({ ssoEnabled: false }) });
    renderAt("/login?sso=off");
    expect(await screen.findByRole("alert")).toHaveTextContent("Single sign-on is turned off.");
    expect(screen.getByLabelText("Password")).toBeInTheDocument();
  });

  it("never leaves the page empty: with no other way in, the password form stays", async () => {
    fakeServer({ "GET /auth/state": state({ ssoEnabled: false, localLoginEnabled: false }) });
    renderAt("/login");
    expect(await screen.findByLabelText("Password")).toBeInTheDocument();
  });

  it("shows a failure's detail", async () => {
    fakeServer({ "GET /auth/state": state({ ssoEnabled: true }) });
    renderAt("/login?sso=failed&detail=The+issuer+didn%27t+answer.");
    expect(await screen.findByRole("alert")).toHaveTextContent("The issuer didn't answer.");
  });
});

describe("the way back from Settings", () => {
  it("goes to the torrent list from the menu's first item", async () => {
    fakeServer({
      "GET /auth/state": {
        status: 200,
        body: { setupRequired: false, authenticated: true, localLoginEnabled: true },
      },
      "GET /me/preferences": { status: 200, body: {} },
    });
    const router = renderAt("/settings/seeding");
    const back = await screen.findByRole("link", { name: "Back to torrents" });
    // Only the page shown is marked current, not the way back.
    expect(back).not.toHaveAttribute("aria-current");
    expect(screen.getByRole("link", { name: "Seeding" })).toHaveAttribute("aria-current", "page");
    await userEvent.click(back);
    await screen.findByRole("grid", { name: "Torrents" });
    expect(router.state.location.pathname).toBe("/");
  });
});
