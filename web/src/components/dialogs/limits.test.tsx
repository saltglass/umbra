import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Torrent } from "@/lib/torrents";
import { CategoryLimitsDialog, LimitsDialog } from "./LimitsDialog";

type Call = { key: string; body: unknown };

/** Answers API calls from a table keyed by "METHOD /path", and records them. */
function fakeServer(routes: Record<string, (body: unknown) => { status: number; body?: unknown }>) {
  const calls: Call[] = [];
  vi.stubGlobal("fetch", async (req: Request) => {
    const url = new URL(req.url);
    const key = `${req.method} ${url.pathname.replace(/^\/api\/v1/, "")}`;
    const text = await req.text();
    const body = text ? JSON.parse(text) : undefined;
    calls.push({ key, body });
    const reply = routes[key]?.(body) ?? { status: 404, body: { code: "x", message: "no" } };
    return new Response(reply.body === undefined ? null : JSON.stringify(reply.body), {
      status: reply.status,
      headers: { "Content-Type": "application/json" },
    });
  });
  return calls;
}

function wrapper({ children }: { children: ReactNode }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

const hash = "a".repeat(40);
const film = { hash, name: "Made.Up.Film", category: "radarr" } as Torrent;
const downloads = {
  folder: "/downloads",
  incompleteFolder: "",
  defaultFolder: "/downloads",
  lowSpaceWarningGB: 5,
  categories: [{ name: "radarr", folder: "/films", ratio: 2, uploadLimitKBs: 512 }],
};
const seeding = { ratio: null, seedingMinutes: 10080, inactiveMinutes: null };
const none = {
  ratio: null,
  seedingMinutes: null,
  inactiveMinutes: null,
  downloadLimitKBs: 0,
  uploadLimitKBs: 0,
};

afterEach(() => vi.unstubAllGlobals());

describe("a torrent's Limits dialog", () => {
  it("says what following gives, and saves only what changed", async () => {
    const calls = fakeServer({
      [`GET /torrents/${hash}/limits`]: () => ({
        status: 200,
        body: {
          own: none,
          inForce: { ...none, from: {} },
          category: "radarr",
        },
      }),
      "GET /settings/downloads": () => ({ status: 200, body: downloads }),
      "GET /settings/seeding": () => ({ status: 200, body: seeding }),
      "PUT /torrents/limits": () => ({ status: 204 }),
    });
    const onClose = vi.fn();
    render(<LimitsDialog torrents={[film]} onClose={onClose} />, { wrapper });
    const ratio = await screen.findByRole("combobox", { name: "Seed ratio" });
    expect(ratio).toHaveTextContent("As the category radarr: 2");
    expect(screen.getByRole("combobox", { name: "Seeding time" })).toHaveTextContent(
      "As Settings → Seeding: 168 h",
    );
    expect(screen.getByLabelText("Upload limit")).toHaveAttribute(
      "placeholder",
      "As the category radarr: 0.5 MB/s",
    );

    const user = userEvent.setup();
    await user.click(ratio);
    await user.click(await screen.findByRole("option", { name: "Its own" }));
    await user.type(screen.getByLabelText("Seed ratio, its own"), "1.5");
    await user.type(screen.getByLabelText("Download limit"), "0.5");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    const put = calls.find((c) => c.key === "PUT /torrents/limits");
    expect(put?.body).toEqual({ hashes: [hash], ratio: 1.5, downloadLimitKBs: 512 });
  });

  it("refuses a goal that isn't a number, without asking the server", async () => {
    const calls = fakeServer({
      [`GET /torrents/${hash}/limits`]: () => ({
        status: 200,
        body: { own: { ...none, ratio: 3 }, inForce: { ...none, from: {} }, category: "" },
      }),
      "GET /settings/downloads": () => ({ status: 200, body: downloads }),
      "GET /settings/seeding": () => ({ status: 200, body: seeding }),
    });
    render(<LimitsDialog torrents={[{ ...film, category: "" }]} onClose={() => {}} />, { wrapper });
    const own = await screen.findByLabelText("Seed ratio, its own");
    expect(own).toHaveValue("3");
    const user = userEvent.setup();
    await user.clear(own);
    await user.type(own, "lots");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Enter a number.");
    expect(calls.some((c) => c.key === "PUT /torrents/limits")).toBe(false);
  });
});

describe("a category's Limits dialog", () => {
  it("saves the category's goals with it, keeping its folder", async () => {
    const calls = fakeServer({
      "GET /settings/downloads": () => ({ status: 200, body: downloads }),
      "GET /settings/seeding": () => ({ status: 200, body: seeding }),
      "PUT /settings/downloads": (b) => ({ status: 200, body: b }),
    });
    const onClose = vi.fn();
    render(<CategoryLimitsDialog name="radarr" onClose={onClose} />, { wrapper });
    const seedingTime = await screen.findByRole("combobox", { name: "Seeding time" });
    expect(seedingTime).toHaveTextContent("As Settings → Seeding: 168 h");
    const user = userEvent.setup();
    await user.click(seedingTime);
    await user.click(await screen.findByRole("option", { name: "No goal for this category" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    const put = calls.find((c) => c.key === "PUT /settings/downloads")?.body as typeof downloads;
    expect(put.categories).toEqual([
      { name: "radarr", folder: "/films", ratio: 2, seedingMinutes: -1, uploadLimitKBs: 512 },
    ]);
    expect(put.folder).toBe("/downloads");
  });
});
