import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createEvent, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { Toaster } from "sonner";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { components } from "@/api/schema";
import { FilesTab } from "@/components/detail/DetailTabs";
import { CreateDialog } from "@/components/dialogs/CreateDialog";
import { offeredName, saveFrom } from "@/hooks/files";
import type { Torrent } from "@/lib/torrents";
import { BackupPage } from "@/pages/BackupPage";
import { DownloadsPage } from "@/pages/settings/BasicPages";
import { choosePlatform } from ".";

// The desktop app's file features, against a made-up shell: Tauri's
// `invoke`, which umbra-desktop's src-tauri/src/files.rs answers.
const invoke = vi.hoisted(() => vi.fn());
vi.mock("@tauri-apps/api/core", () => ({ invoke }));

const inApp = {
  setupRequired: false,
  authenticated: true,
  via: "launch",
  localLoginEnabled: true,
  ssoEnabled: false,
} as const;
const downloads = {
  folder: "/home/dan/Downloads",
  defaultFolder: "/home/dan/Downloads",
  incompleteFolder: "",
  watchFolder: "",
  lowSpaceWarningGB: 5,
  categories: [{ name: "tv", folder: "/home/dan/TV" }],
};
const hash = "a".repeat(40);

type Answer = (body: unknown, url: URL) => Response;
function server(routes: Record<string, Answer>) {
  const calls: { key: string; body: unknown; search: string }[] = [];
  vi.stubGlobal("fetch", async (input: Request | string) => {
    const req = typeof input === "string" ? undefined : input;
    const url = new URL(req?.url ?? (input as string), "http://localhost");
    const key = `${req?.method ?? "GET"} ${url.pathname.replace(/^\/api\/v1/, "")}`;
    const text = (await req?.text()) ?? "";
    const body = text ? JSON.parse(text) : undefined;
    calls.push({ key, body, search: url.search });
    return routes[key]?.(body, url) ?? Response.json({ code: "x", message: "no" }, { status: 404 });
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

beforeEach(() => {
  invoke.mockReset();
  choosePlatform(inApp);
});
afterEach(() => vi.unstubAllGlobals());

describe("Browse", () => {
  const settings = () =>
    server({
      "GET /settings/downloads": () => Response.json(downloads),
      "PUT /settings/downloads": (b) => Response.json(b),
    });

  it("saves the folder chosen, opening at the one set now", async () => {
    const calls = settings();
    invoke.mockResolvedValue("/mnt/big");
    render(<DownloadsPage />, { wrapper });
    await waitFor(() =>
      expect(screen.getByLabelText("Download folder")).toHaveValue(downloads.folder),
    );
    await userEvent.click(screen.getByRole("button", { name: "Choose the download folder" }));
    expect(invoke).toHaveBeenCalledWith("pick", { folder: true, start: downloads.folder });
    await waitFor(() =>
      expect(calls.find((c) => c.key.startsWith("PUT"))?.body).toMatchObject({
        folder: "/mnt/big",
        categories: downloads.categories,
      }),
    );
  });

  it("changes nothing when cancelled", async () => {
    const calls = settings();
    invoke.mockResolvedValue(null);
    render(<DownloadsPage />, { wrapper });
    await userEvent.click(await screen.findByRole("button", { name: "Choose the folder for tv" }));
    await waitFor(() => expect(invoke).toHaveBeenCalled());
    expect(calls.some((c) => c.key.startsWith("PUT"))).toBe(false);
  });
});

describe("Show in folder", () => {
  const t = { hash, name: "Album", progress: 0.5, state: "downloading" } as Torrent;
  const files: components["schemas"]["TorrentFile"][] = [
    { index: 0, path: "Album/01.flac", size: 100, done: 40, priority: "normal" },
    { index: 1, path: "Album/02.flac", size: 100, done: 0, priority: "normal" },
  ];

  it("asks Umbra where the file is, and never offers to save it", async () => {
    const calls = server({
      [`GET /torrents/${hash}/location`]: () => Response.json({ path: "/d/Album/01.flac" }),
    });
    render(<FilesTab t={t} files={files} />, { wrapper });
    await userEvent.click(screen.getByRole("button", { name: "Show 01.flac in its folder" }));
    await waitFor(() =>
      expect(invoke).toHaveBeenCalledWith("show_in_folder", { path: "/d/Album/01.flac" }),
    );
    expect(calls.find((c) => c.key.endsWith("/location"))?.search).toBe("?file=0");
    // Nothing of it on the disk yet; and nothing to save to this computer.
    expect(screen.queryByRole("button", { name: /02.flac in its folder/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /to this computer/ })).toBeNull();
  });

  it("says why it can't", async () => {
    server({
      [`GET /torrents/${hash}/location`]: () =>
        Response.json({ code: "not_there", message: "Can't show it: moving." }, { status: 409 }),
    });
    render(<FilesTab t={t} files={files} />, { wrapper });
    await userEvent.click(screen.getByRole("button", { name: "Show 01.flac in its folder" }));
    expect(await screen.findByText("Can't show it: moving.")).toBeInTheDocument();
    expect(invoke).not.toHaveBeenCalled();
  });
});

describe("saving what Umbra makes", () => {
  it("reads the name the server offers", () => {
    const named = (header: string) =>
      offeredName(new Response("", { headers: { "Content-Disposition": header } }), "else");
    expect(named('attachment; filename="01 Intro.torrent"')).toBe("01 Intro.torrent");
    expect(named("attachment; filename=Album.torrent")).toBe("Album.torrent");
    expect(named("attachment; filename*=utf-8''C%C3%B4t%C3%A9.torrent")).toBe("Côté.torrent");
    expect(named('attachment; filename="a \\"b\\".torrent"')).toBe('a "b".torrent');
    expect(named("attachment")).toBe("else");
  });

  it("hands the app the files, and says where they went", async () => {
    server({
      "GET /a": () =>
        new Response("hello", { headers: { "Content-Disposition": "attachment; filename=a.txt" } }),
    });
    invoke.mockResolvedValue("/home/dan/a.txt");
    render(<Toaster />);
    await saveFrom(["/a"], "else");
    expect(invoke).toHaveBeenCalledWith("save_files", {
      files: [{ name: "a.txt", base64: btoa("hello") }],
    });
    expect(await screen.findByText("Saved to /home/dan/a.txt")).toBeInTheDocument();
  });

  it("saves nothing the server refused, and shows the app's own reasons", async () => {
    server({ "GET /b": () => new Response("x") });
    render(<Toaster />);
    await saveFrom(["/missing"], "else");
    expect(invoke).not.toHaveBeenCalled();
    invoke.mockRejectedValue("Couldn't save it: the disk is full");
    await saveFrom(["/b"], "else");
    expect(await screen.findByText("Couldn't save it: the disk is full")).toBeInTheDocument();
  });

  it("a cancelled backup doesn't say it was saved", async () => {
    server({ "GET /system/backup": () => new Response("tar") });
    invoke.mockResolvedValue(null);
    render(<BackupPage />, { wrapper });
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(invoke).toHaveBeenCalled());
    expect(await screen.findByRole("button", { name: "Save" })).toBeEnabled();
    expect(screen.queryByText(/Saved as/)).toBeNull();
  });
});

describe("Create torrent", () => {
  const open = () => {
    const calls = server({
      "GET /settings/downloads": () => Response.json(downloads),
      "POST /creations/preview": () =>
        Response.json({ name: "x", files: 3, size: 300, pieceLength: 16384, pieces: 1 }),
    });
    render(<CreateDialog knownTags={[]} onClose={() => {}} />, { wrapper });
    return calls;
  };
  const drop = (paths: string[] | undefined, items: unknown[] = []) => {
    const zone = screen.getByRole("group", { name: "Drop a file or a folder" });
    const e = createEvent.drop(zone, { dataTransfer: { items, files: [] } });
    if (paths) Object.assign(e, { umbraPaths: paths });
    fireEvent(zone, e);
  };

  it("shares a chosen folder from where it is, uploading nothing", async () => {
    const calls = open();
    expect(screen.queryByRole("tab")).toBeNull();
    invoke.mockResolvedValue("C:\\Users\\dan\\TV\\Show");
    await userEvent.click(screen.getByRole("button", { name: "A folder" }));
    expect(await screen.findByText("C:\\Users\\dan\\TV\\Show")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Next" }));
    await waitFor(() =>
      expect(calls.find((c) => c.key === "POST /creations/preview")?.body).toMatchObject({
        path: "C:\\Users\\dan\\TV\\Show",
      }),
    );
    expect(calls.some((c) => c.key.includes("/uploads"))).toBe(false);
  });

  it("takes a drop by its path, but only one", async () => {
    open();
    drop(["/home/dan/a", "/home/dan/b"]);
    expect(await screen.findByText(/Choose one file, or one folder/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Next" })).toBeDisabled();
    drop(["/home/dan/TV/Show"]);
    expect(await screen.findByText("/home/dan/TV/Show")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Next" })).toBeEnabled();
  });

  it("copies in a drop that comes without a path, and says so", async () => {
    open();
    const file = new File(["abc"], "film.mkv");
    const entry = { isFile: true, name: "film.mkv", file: (ok: (f: File) => void) => ok(file) };
    drop(undefined, [{ webkitGetAsEntry: () => entry }]);
    expect(await screen.findByText("film.mkv")).toBeInTheDocument();
    expect(screen.getByText("It will be copied into /home/dan/Downloads.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Next" })).toBeEnabled();
  });
});
