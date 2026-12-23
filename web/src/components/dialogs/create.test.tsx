import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { uploads, workNote } from "@/hooks/creations";
import { type Creation, feed } from "@/hooks/feed";
import { badTracker, CreateDialog, pick, trackerTiers } from "./CreateDialog";

afterEach(() => vi.unstubAllGlobals());

function wrapper({ children }: { children: ReactNode }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

type Reply = { status: number; body?: unknown };
type Route = (body: unknown, url: URL, raw: BodyInit | null | undefined) => Reply | Promise<Reply>;

/** Answers API calls (fetch with a Request or a URL) from routes keyed by "METHOD /path" (a regexp). */
function fakeServer(routes: Record<string, Route>) {
  const calls: { key: string; body: unknown; url: URL }[] = [];
  vi.stubGlobal("fetch", async (input: Request | string, init?: RequestInit) => {
    const req = typeof input === "string" ? undefined : input;
    const url = new URL(typeof input === "string" ? input : input.url, "http://localhost");
    const method = req?.method ?? init?.method ?? "GET";
    const key = `${method} ${url.pathname.replace(/^\/api\/v1/, "")}`;
    let body: unknown;
    if (req) {
      const text = await req.text();
      body = text ? JSON.parse(text) : undefined;
    }
    calls.push({ key, body, url });
    const route = Object.entries(routes).find(([k]) => new RegExp(`^${k}$`).test(key))?.[1];
    const reply = route
      ? await route(body, url, init?.body)
      : { status: 404, body: { code: "x", message: "no" } };
    return new Response(reply.body === undefined ? null : JSON.stringify(reply.body), {
      status: reply.status,
      headers: { "Content-Type": "application/json" },
    });
  });
  return calls;
}

const file = (name: string, size: number) => new File([new Uint8Array(size)], name);

describe("the details", () => {
  it("reads tiers of trackers, a blank line between tiers", () => {
    expect(trackerTiers("udp://a:1\n https://b/x \n\n\nhttp://c/announce\n")).toEqual([
      ["udp://a:1", "https://b/x"],
      ["http://c/announce"],
    ]);
    expect(trackerTiers("\n \n")).toEqual([]);
    expect(badTracker("udp://a:1\nhttps://b/x")).toBeUndefined();
    expect(badTracker("udp://a:1\nmagnet:?xt=urn")).toBe("magnet:?xt=urn");
    expect(badTracker("tracker.example.org")).toBe("tracker.example.org");
  });
});

describe("choosing files to upload", () => {
  it("is one file, or everything in one folder, without hidden files", () => {
    const folder = pick([
      { path: "Holiday/b.jpg", file: file("b.jpg", 5) },
      { path: "Holiday/.DS_Store", file: file(".DS_Store", 1) },
      { path: "Holiday/a.jpg", file: file("a.jpg", 3) },
      { path: "Holiday/.git/HEAD", file: file("HEAD", 1) },
    ]);
    expect(folder.problem).toBeUndefined();
    expect(folder.files.map((f) => f.path)).toEqual(["Holiday/a.jpg", "Holiday/b.jpg"]);
    expect(folder).toMatchObject({ size: 8, hidden: 2 });

    expect(pick([{ path: "notes.txt", file: file("notes.txt", 2) }]).problem).toBeUndefined();
    expect(
      pick([
        { path: "a.txt", file: file("a.txt", 1) },
        { path: "b.txt", file: file("b.txt", 1) },
      ]).problem,
    ).toMatch(/one file, or one folder/);
    expect(
      pick([
        { path: "A/x", file: file("x", 1) },
        { path: "B/x", file: file("x", 1) },
      ]).problem,
    ).toMatch(/one file, or one folder/);
    expect(pick([{ path: ".hidden", file: file(".hidden", 1) }]).problem).toMatch(
      /nothing to share/,
    );
    expect(pick([{ path: "empty.txt", file: file("empty.txt", 0) }]).problem).toMatch(/empty/);
  });
});

describe("the uploader", () => {
  it("carries on an unfinished upload, retries a dropped chunk, then makes the torrent", async () => {
    const files = [
      { path: "Album/a.flac", file: file("a.flac", 10) },
      { path: "Album/b.txt", file: file("b.txt", 4) },
    ];
    // The server already has 6 bytes of a.flac from an earlier try.
    const received: [number, number] = [6, 0];
    let dropped = false;
    const upload = () => ({
      id: "up1",
      name: "Album",
      folder: "/downloads",
      path: "/downloads/Album",
      size: 14,
      received: received[0] + received[1],
      complete: received[0] === 10 && received[1] === 4,
      started: "2026-11-07T00:00:00Z",
      updated: "2026-11-07T00:00:00Z",
      files: [
        { path: "Album/a.flac", size: 10, received: received[0] },
        { path: "Album/b.txt", size: 4, received: received[1] },
      ],
    });
    const calls = fakeServer({
      "GET /uploads": () => ({ status: 200, body: [upload()] }),
      "POST /uploads": () => ({ status: 500 }), // never: the unfinished one is carried on
      "PUT /uploads/up1/files/\\d": async (_b, url, raw) => {
        const index = Number(url.pathname.split("/").pop());
        const offset = Number(url.searchParams.get("offset"));
        if (index === 1 && !dropped) {
          dropped = true;
          throw new TypeError("network down");
        }
        const i = index as 0 | 1;
        if (offset !== received[i]) return { status: 409, body: { received: received[i] } };
        received[i] = offset + (raw as Blob).size;
        return { status: 200, body: { received: received[i] } };
      },
      "POST /creations": (body) => ({
        status: 201,
        body: { id: "c1", name: "Album", state: "queued", ...(body as object) },
      }),
    });

    const key = await uploads.start(files, "", { seed: true, trackers: [] });
    await waitFor(
      () => expect(uploads.getJobs().find((j) => j.key === key)?.phase).toBe("making"),
      {
        timeout: 4000,
      },
    );
    const job = uploads.getJobs().find((j) => j.key === key);
    expect(job).toMatchObject({ creationId: "c1", sent: 14, uploadId: "up1" });
    expect(received).toEqual([10, 4]);
    // a.flac went on from byte 6, not 0; b.txt was tried twice.
    const puts = calls.filter((c) => c.key.startsWith("PUT"));
    expect(
      puts.map((c) => `${c.key.split("/").pop()}@${c.url.searchParams.get("offset")}`),
    ).toEqual(["0@6", "1@0", "1@0"]);
    expect(calls.find((c) => c.key === "POST /creations")?.body).toEqual({
      seed: true,
      trackers: [],
      upload: "up1",
    });
    uploads.forget(key);
  });

  it("says why the server refused an upload", async () => {
    fakeServer({
      "GET /uploads": () => ({ status: 200, body: [] }),
      "POST /uploads": () => ({
        status: 422,
        body: {
          code: "invalid",
          message: "Some fields need attention.",
          fields: { files: "There's already something called X." },
        },
      }),
    });
    await expect(uploads.start([{ path: "X", file: file("X", 1) }], "", {})).rejects.toMatchObject({
      fields: { files: "There's already something called X." },
    });
    expect(uploads.getJobs()).toEqual([]);
  });
});

describe("the status bar's note", () => {
  const c = (over: Partial<Creation>): Creation => ({
    id: "c",
    name: "N",
    path: "/d/N",
    state: "reading",
    files: 1,
    size: 200,
    read: 76,
    pieceLength: 16384,
    pieces: 1,
    private: false,
    seeding: false,
    started: "2026-11-07T00:00:00Z",
    ...over,
  });
  it("says what's under way, an upload first", () => {
    expect(workNote([], [c({ state: "done" })])).toBeUndefined();
    expect(workNote([], [c({})])?.label).toBe("Creating a torrent: 38%");
    expect(workNote([], [c({ state: "queued" })])?.label).toBe("Creating a torrent: waiting");
    const up = {
      key: "k",
      name: "Album",
      phase: "uploading" as const,
      sent: 1,
      total: 4,
      retrying: false,
    };
    expect(workNote([up], [c({})])).toMatchObject({ label: "Uploading Album: 25%", jobKey: "k" });
  });
});

describe("CreateDialog", () => {
  it("makes a torrent of a folder on the server, with what was chosen", async () => {
    const calls = fakeServer({
      "GET /settings/downloads": () => ({
        status: 200,
        body: {
          folder: "/dl",
          defaultFolder: "/dl",
          categories: [{ name: "movies", folder: "/dl/movies" }],
          incompleteFolder: "",
          watchFolder: "",
          lowSpaceWarningGB: 5,
        },
      }),
      "GET /folders": (_b, url) =>
        url.searchParams.get("path") === "/dl/movies"
          ? {
              status: 200,
              body: {
                path: "/dl/movies",
                entries: [
                  { name: "Film", path: "/dl/movies/Film", folder: true },
                  { name: "a.mkv", path: "/dl/movies/a.mkv", folder: false, size: 1024 },
                ],
              },
            }
          : {
              status: 200,
              body: { entries: [{ name: "movies", path: "/dl/movies", folder: true }] },
            },
      "POST /creations/preview": () => ({
        status: 200,
        body: { name: "Film", files: 2, size: 3 << 20, pieceLength: 16384, pieces: 192 },
      }),
      "GET /creations": () => ({ status: 200, body: [] }),
      "POST /creations": (body) => ({
        status: 201,
        body: {
          id: "c9",
          name: "Film",
          path: "/dl/movies/Film",
          state: "queued",
          files: 2,
          size: 3 << 20,
          read: 0,
          pieceLength: 16384,
          pieces: 192,
          private: true,
          seeding: false,
          started: "2026-11-07T00:00:00Z",
          ...(body as object),
        },
      }),
    });
    const user = userEvent.setup();
    render(<CreateDialog knownTags={[]} onClose={() => {}} />, { wrapper });

    await user.click(await screen.findByRole("option", { name: /movies/ }));
    await user.click(await screen.findByRole("option", { name: /^Film/ }));
    await user.click(screen.getByRole("button", { name: "Next" }));
    expect(await screen.findByText(/2 files, 3\.0 MB, 192 pieces of 16 KB/)).toBeInTheDocument();
    const priv = screen.getByRole("checkbox", { name: /Private torrent/ });
    expect(priv).not.toBeChecked();
    await user.type(
      screen.getByLabelText(/Trackers/),
      "udp://t.example:1/announce{enter}{enter}https://u.example/a",
    );
    expect(priv).toBeChecked(); // private once there are trackers
    await user.click(screen.getByRole("button", { name: "Create torrent" }));
    expect(
      await screen.findByRole("heading", { name: "Creating the torrent" }),
    ).toBeInTheDocument();
    expect(calls.find((c) => c.key === "POST /creations")?.body).toEqual({
      path: "/dl/movies/Film",
      trackers: [["udp://t.example:1/announce"], ["https://u.example/a"]],
      private: true,
      pieceLength: 0,
      seed: true,
      category: "movies", // the folder is in movies' folder
      tags: [],
    });
  });

  it("won't go on with an address that isn't a tracker's", async () => {
    fakeServer({
      "GET /settings/downloads": () => ({ status: 200, body: { folder: "/dl", categories: [] } }),
      "GET /folders": (_b, url) => ({
        status: 200,
        body: url.searchParams.get("path")
          ? { path: "/dl", entries: [{ name: "x.bin", path: "/dl/x.bin", folder: false, size: 5 }] }
          : { entries: [{ name: "Downloads", path: "/dl", folder: true }] },
      }),
      "POST /creations/preview": () => ({
        status: 200,
        body: { files: 1, size: 5, pieceLength: 16384, pieces: 1 },
      }),
    });
    const user = userEvent.setup();
    render(<CreateDialog knownTags={[]} onClose={() => {}} />, { wrapper });
    await user.click(await screen.findByRole("option", { name: /Downloads/ }));
    await user.click(await screen.findByRole("option", { name: /x\.bin/ }));
    await user.click(screen.getByRole("button", { name: "Next" }));
    await user.type(await screen.findByLabelText(/Trackers/), "tracker.example.org");
    expect(screen.getByText(/isn't a tracker's address/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Create torrent" })).toBeDisabled();
  });
});

describe("following an upload to its torrent", () => {
  it("shows the made torrent, not that it's gone, once the upload is forgotten", async () => {
    vi.stubGlobal(
      "EventSource",
      class {
        addEventListener() {}
        close() {}
      },
    );
    const upload = {
      id: "up1",
      name: "a.txt",
      size: 3,
      received: 0,
      files: [{ path: "a.txt", size: 3, received: 0 }],
    };
    const making = {
      id: "c1",
      name: "a.txt",
      path: "/d/a.txt",
      state: "queued",
      files: 1,
      size: 3,
      read: 0,
      pieceLength: 16384,
      pieces: 1,
      private: false,
      seeding: false,
      started: new Date().toISOString(),
    } as Creation;
    let started = false;
    fakeServer({
      "GET /uploads": () => ({ status: 200, body: started ? [upload] : [] }),
      "POST /uploads": () => {
        started = true;
        return { status: 201, body: upload };
      },
      "PUT /uploads/up1/files/0": () => ({ status: 200, body: { received: 3 } }),
      "GET /creations": () => ({ status: 200, body: [] }),
      "POST /creations": () => ({ status: 201, body: making }),
    });
    feed.setCreations([]); // the tests above share it
    const jobKey = await uploads.start([{ path: "a.txt", file: file("a.txt", 3) }], "", {});
    render(<CreateDialog follow={{ jobKey }} knownTags={[]} onClose={() => {}} />, { wrapper });
    await waitFor(() => expect(feed.getState().creations).toHaveLength(1));
    act(() => feed.setCreations([{ ...making, state: "done", seeding: true }]));
    await waitFor(() => expect(uploads.getJobs()).toEqual([]));
    expect(await screen.findByText("Torrent made")).toBeInTheDocument();
    expect(screen.getByText(/seeding from/)).toBeInTheDocument();
    expect(screen.queryByText(/isn't being made any more/)).toBeNull();
  });
});
