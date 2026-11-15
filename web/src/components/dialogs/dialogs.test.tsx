import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, renderHook, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { Toaster } from "sonner";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useActions } from "@/hooks/actions";
import type { Torrent } from "@/lib/torrents";
import { AddDialog } from "./AddDialog";
import { RemoveDialog } from "./RemoveMove";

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
    const route =
      routes[key] ?? Object.entries(routes).find(([k]) => new RegExp(`^${k}$`).test(key))?.[1];
    const reply = route ? route(body) : { status: 404, body: { code: "x", message: "no" } };
    return new Response(reply.body === undefined ? null : JSON.stringify(reply.body), {
      status: reply.status,
      headers: { "Content-Type": "application/json" },
    });
  });
  return calls;
}

function wrapper({ children }: { children: ReactNode }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return (
    <QueryClientProvider client={qc}>
      {children}
      <Toaster />
    </QueryClientProvider>
  );
}

const torrent = (n: number, over: Partial<Torrent> = {}): Torrent => ({
  hash: String(n).padStart(40, "0"),
  name: `Made.Up.${n}`,
  size: 1024 ** 3,
  progress: 0.5,
  state: "downloading",
  downSpeed: 0,
  upSpeed: 0,
  ratio: 0,
  category: "",
  tags: [],
  addedAt: new Date().toISOString(),
  savePath: "/downloads",
  seeds: 0,
  seedsTotal: 0,
  peers: 0,
  peersTotal: 0,
  downloaded: 0,
  uploaded: 0,
  seedTimeSeconds: 0,
  queuePosition: 0,
  ...over,
});

afterEach(() => vi.unstubAllGlobals());

describe("RemoveDialog", () => {
  it("keeps the files unless deleting them is chosen, and says how much that frees", async () => {
    const calls = fakeServer({ "POST /torrents/remove": () => ({ status: 204 }) });
    const onClose = vi.fn();
    const ts = [torrent(1), torrent(2), torrent(3)];
    render(<RemoveDialog torrents={ts} onClose={onClose} />, { wrapper });
    expect(screen.getByRole("heading", { name: "Remove 3 torrents" })).toBeInTheDocument();
    expect(screen.getByText("Made.Up.1, Made.Up.2 and 1 more.")).toBeInTheDocument();
    const del = screen.getByRole("radio", { name: /Remove and delete files \(1\.5 GB\)/ });
    expect(screen.getByRole("radio", { name: /^Remove torrent/ })).toBeChecked();

    await userEvent.click(screen.getByRole("button", { name: "Remove 3 torrents" }));
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    expect(calls.find((c) => c.key === "POST /torrents/remove")?.body).toEqual({
      hashes: ts.map((t) => t.hash),
      deleteFiles: false,
    });

    await userEvent.click(del);
    await userEvent.click(screen.getByRole("button", { name: "Remove 3 torrents" }));
    await waitFor(() =>
      expect(calls.filter((c) => c.key === "POST /torrents/remove").at(-1)?.body).toMatchObject({
        deleteFiles: true,
      }),
    );
  });
});

describe("RemoveDialog for a torrent made from the person's own files", () => {
  it("says deleting deletes their original files, and still keeps them by default", () => {
    fakeServer({});
    render(
      <RemoveDialog torrents={[torrent(1, { madeFromOwnFiles: true })]} onClose={() => {}} />,
      {
        wrapper,
      },
    );
    expect(screen.getByRole("radio", { name: /^Remove torrent/ })).toBeChecked();
    expect(
      screen.getByText(
        "Also deletes the files from disk. These are your original files, not a download. This can’t be undone.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/downloaded data/)).not.toBeInTheDocument();
  });
});

describe("AddDialog", () => {
  it("fetches a magnet link's details, adds it now on request, and stops waiting on close", async () => {
    const hash = "ab".repeat(20);
    const magnet = `magnet:?xt=urn:btih:${hash}&dn=Some.Thing`;
    const calls = fakeServer({
      "GET /settings/downloads": () => ({
        status: 200,
        body: { folder: "", defaultFolder: "/downloads", incompleteFolder: "", categories: [] },
      }),
      "POST /torrents/inspect": () => ({
        status: 200,
        body: {
          hash,
          name: "Some.Thing",
          detailsKnown: false,
          private: false,
          trackers: [],
          waiting: true,
          peers: 3,
        },
      }),
      [`GET /torrents/inspect/${hash}`]: () => ({
        status: 200,
        body: {
          hash,
          name: "Some.Thing",
          detailsKnown: false,
          private: false,
          trackers: [],
          waiting: true,
          peers: 3,
        },
      }),
      "POST /torrents": () => ({ status: 200, body: { hash, alreadyAdded: false } }),
      [`DELETE /torrents/inspect/${hash}`]: () => ({ status: 204 }),
    });
    const onClose = vi.fn();
    const { unmount } = render(
      <AddDialog initialText={magnet} knownTags={[]} onClose={onClose} />,
      { wrapper },
    );

    expect(await screen.findByText(/Fetching details… connected to 3 peers/)).toBeInTheDocument();
    expect(calls.find((c) => c.key === "POST /torrents/inspect")?.body).toEqual({
      magnet,
      fetchDetails: true,
    });
    expect(screen.getByText("1 new")).toBeInTheDocument();

    // Close: the wait is called off.
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onClose).toHaveBeenCalled();
    await waitFor(() =>
      expect(calls.some((c) => c.key === `DELETE /torrents/inspect/${hash}`)).toBe(true),
    );
    unmount();

    // Again, and "Add now" this time: added with the dialog's choices.
    render(<AddDialog initialText={magnet} knownTags={[]} onClose={() => {}} />, { wrapper });
    await screen.findByText(/Fetching details/);
    await userEvent.click(screen.getByRole("checkbox", { name: /Start paused/ }));
    const addNow = screen.getAllByRole("button", { name: "Add now" });
    await userEvent.click(addNow[0] as HTMLElement);
    await waitFor(() =>
      expect(calls.find((c) => c.key === "POST /torrents")?.body).toEqual({
        magnet,
        tags: [],
        paused: true,
      }),
    );
  });
});

describe("useActions", () => {
  it("undoes a pause by resuming only the torrents that were running", async () => {
    const calls = fakeServer({ "POST /torrents/actions": () => ({ status: 204 }) });
    const { result } = renderHook(() => useActions(), { wrapper });
    const ts = [torrent(1), torrent(2, { state: "paused" })];
    act(() => result.current.pause(ts));
    const undo = await screen.findByRole("button", { name: "Undo" });
    await userEvent.click(undo);
    await waitFor(() =>
      expect(calls.filter((c) => c.key === "POST /torrents/actions")).toHaveLength(2),
    );
    const [pause, resume] = calls.filter((c) => c.key === "POST /torrents/actions");
    expect(pause?.body).toEqual({ action: "pause", hashes: [ts[0]?.hash, ts[1]?.hash] });
    expect(resume?.body).toEqual({ action: "resume", hashes: [ts[0]?.hash] });
  });
});
