import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { toast } from "sonner";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { components } from "@/api/schema";
import { savable } from "@/components/torrents/RowMenu";
import { download, torrentDataHref } from "@/hooks/download";
import type { Torrent } from "@/lib/torrents";
import { FilesTab } from "./DetailTabs";

type TorrentFile = components["schemas"]["TorrentFile"];

const t = {
  hash: "a".repeat(40),
  name: "Album",
  progress: 0.5,
  state: "downloading",
} as Torrent;

const files: TorrentFile[] = [
  { index: 0, path: "Album/01.flac", size: 100, done: 100, priority: "normal" },
  { index: 1, path: "Album/02.flac", size: 100, done: 40, priority: "normal" },
];

function wrapper({ children }: { children: ReactNode }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

/** A server whose Settings → Security has file downloads on or off. */
function server(on: boolean, answers: Record<string, Response> = {}) {
  const calls: string[] = [];
  vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
    calls.push(url);
    for (const [part, res] of Object.entries(answers)) if (url.includes(part)) return res.clone();
    if (url.includes("/settings/security"))
      return Response.json({
        localLoginEnabled: true,
        bypassNetworks: [],
        trustedProxies: [],
        sessionDays: 30,
        apiKey: "k",
        appPassword: "p",
        fileDownloads: on,
      });
    return Response.json({});
  });
  return calls;
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("saving files to this computer", () => {
  it("offers a complete file, not one still downloading, and asks the server first", async () => {
    const calls = server(true, {
      "?check=true": Response.json({ name: "01.flac", size: 100, zip: false }),
    });
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    render(<FilesTab t={t} files={files} />, { wrapper });
    const save = await screen.findByRole("button", { name: "Save 01.flac to this computer" });
    expect(screen.queryByRole("button", { name: "Save 02.flac to this computer" })).toBeNull();
    await userEvent.setup().click(save);
    await waitFor(() => expect(click).toHaveBeenCalled());
    expect(calls.some((u) => u.endsWith("/torrents/" + t.hash + "/files/0/data?check=true"))).toBe(
      true,
    );
    expect((click.mock.contexts[0] as HTMLAnchorElement).href).toMatch(/\/files\/0\/data$/);
  });

  it("offers nothing once turned off in Settings → Security", async () => {
    const calls = server(false);
    render(<FilesTab t={t} files={files} />, { wrapper });
    await waitFor(() => expect(calls.some((u) => u.includes("/settings/security"))).toBe(true));
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByRole("button", { name: /to this computer/ })).toBeNull();
  });

  it("says why when the server refuses, and doesn't leave the page", async () => {
    server(true, {
      "?check=true": Response.json(
        { code: "not_downloadable", message: "Can't download it: its files are moving." },
        { status: 409 },
      ),
    });
    const error = vi.spyOn(toast, "error");
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    await download(torrentDataHref(t.hash));
    expect(error).toHaveBeenCalledWith("Can't download it: its files are moving.");
    expect(click).not.toHaveBeenCalled();
  });

  it("warns that a big zip can't carry on after a drop, and not for a small one", async () => {
    const info = vi.spyOn(toast, "info").mockImplementation(() => 1);
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    server(true, {
      "?check=true": Response.json({ name: "Season.zip", size: 6 * 1024 ** 3, zip: true }),
    });
    await download(torrentDataHref(t.hash));
    expect(info).toHaveBeenCalledWith("Downloading Season.zip (6.0 GB)", expect.anything());
    expect(click).toHaveBeenCalledTimes(1);

    server(true, { "?check=true": Response.json({ name: "Small.zip", size: 1024, zip: true }) });
    await download(torrentDataHref(t.hash));
    expect(info).toHaveBeenCalledTimes(1);
    expect(click).toHaveBeenCalledTimes(2);
  });

  it("is offered for a whole torrent once it's all there and nothing is moving it", () => {
    expect(savable({ ...t, progress: 1, state: "seeding" })).toBe(true);
    expect(savable({ ...t, progress: 1, state: "paused" })).toBe(true);
    expect(savable({ ...t, progress: 0.99, state: "downloading" })).toBe(false);
    expect(savable({ ...t, progress: 1, state: "moving" })).toBe(false);
    expect(savable({ ...t, progress: 1, state: "missingFiles" })).toBe(false);
  });
});
