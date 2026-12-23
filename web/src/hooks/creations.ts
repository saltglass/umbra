import { useEffect, useRef, useSyncExternalStore } from "react";
import { toast } from "sonner";
import { api, RequestError, unwrap } from "@/api/client";
import type { components } from "@/api/schema";
import { urlBase } from "@/lib/utils";
import { platform } from "@/platform";
import { type Creation, feed } from "./feed";
import { saveFrom } from "./files";
import { errorText } from "./torrents";

export type CreateTorrent = components["schemas"]["CreateTorrent"];
export type Upload = components["schemas"]["Upload"];

/**
 * Create torrent's uploads (M8, docs/m8-plan.md): files from this computer
 * sent to the server to make a torrent of. Each file goes in chunks of at
 * most 8 MB, one after another; the server takes a chunk only where the
 * file's data ends, and says where that is when it doesn't (409), so a
 * retry carries on from there. A dropped connection is retried by itself,
 * waiting a little longer each time. The uploads live here, outside any
 * component, so closing the dialog doesn't stop one; leaving the page does
 * (the browser asks first), and the dialog then offers to carry it on when
 * the same files are chosen again.
 */

/** A file chosen to upload: its path ("Holiday/day1.jpg") and contents. */
export type PickedFile = { path: string; file: File };

export type UploadJob = {
  /** This page's own name for it. */
  key: string;
  name: string;
  phase: "uploading" | "making" | "failed";
  sent: number;
  total: number;
  /** Waiting before trying a chunk again, after a dropped connection. */
  retrying: boolean;
  error?: string;
  /** The server's upload, once started. */
  uploadId?: string;
  /** The torrent being made from it, once asked for. */
  creationId?: string;
};

export const chunkSize = 8 << 20;
/** Waits before each retry of a chunk, in seconds; then it gives up. */
const retryWaits = [1, 2, 5, 10, 20, 30, 30, 30];

type Running = {
  job: UploadJob;
  files: PickedFile[];
  category: string;
  options: Omit<CreateTorrent, "upload" | "path">;
  cancelled: boolean;
};

class Uploads {
  private running = new Map<string, Running>();
  private listeners = new Set<() => void>();
  private snapshot: UploadJob[] = [];

  subscribe = (l: () => void) => {
    this.listeners.add(l);
    return () => this.listeners.delete(l);
  };
  getJobs = () => this.snapshot;

  private changed() {
    this.snapshot = [...this.running.values()].map((r) => ({ ...r.job }));
    for (const l of this.listeners) l();
    const sending = this.snapshot.some((j) => j.phase === "uploading");
    window.onbeforeunload = sending ? () => "An upload is still being sent." : null;
  }

  private update(r: Running, change: Partial<UploadJob>) {
    Object.assign(r.job, change);
    this.changed();
  }

  /**
   * Starts sending files to make a torrent of, and returns the job's key
   * once the server has taken the upload (so a refusal, such as a name
   * already taken, comes back here, as a RequestError). An unfinished
   * upload of the same files to the same place is carried on.
   */
  async start(
    files: PickedFile[],
    category: string,
    options: Omit<CreateTorrent, "upload" | "path">,
  ): Promise<string> {
    const upload = (await findUnfinished(files, category)) ?? (await startUpload(files, category));
    const key = `u${Date.now()}${Math.random().toString(36).slice(2, 6)}`;
    const total = files.reduce((n, f) => n + f.file.size, 0);
    const r: Running = {
      job: {
        key,
        name: upload.name,
        phase: "uploading",
        sent: upload.received,
        total,
        retrying: false,
        uploadId: upload.id,
      },
      files,
      category,
      options,
      cancelled: false,
    };
    this.running.set(key, r);
    this.changed();
    void this.run(r);
    return key;
  }

  /** Tries a failed upload again, from where the server's data ends. */
  retry(key: string) {
    const r = this.running.get(key);
    if (r?.job.phase !== "failed") return;
    this.update(r, { phase: r.job.creationId ? "making" : "uploading", error: undefined });
    void this.run(r);
  }

  /** Stops an upload and deletes what it had sent. */
  async cancel(key: string) {
    const r = this.running.get(key);
    if (!r) return;
    r.cancelled = true;
    this.running.delete(key);
    this.changed();
    if (r.job.uploadId && !r.job.creationId) {
      await api.DELETE("/uploads/{id}", { params: { path: { id: r.job.uploadId } } });
    }
  }

  /** Forgets a job once its torrent is being made (the server has it). */
  forget(key: string) {
    if (this.running.delete(key)) this.changed();
  }

  private async run(r: Running) {
    try {
      if (!r.job.creationId) {
        await this.send(r);
        if (r.cancelled) return;
        const c = await unwrap(
          api.POST("/creations", { body: { ...r.options, upload: r.job.uploadId } }),
        );
        feed.setCreations([...(feed.getState().creations ?? []).filter((x) => x.id !== c.id), c]);
        this.update(r, { phase: "making", creationId: c.id });
      }
    } catch (err) {
      if (!r.cancelled)
        this.update(r, { phase: "failed", retrying: false, error: problemText(err) });
    }
  }

  /** Sends every file's missing chunks. */
  private async send(r: Running) {
    const id = r.job.uploadId as string;
    const status = await unwrap(api.GET("/uploads"));
    const up = status.find((u) => u.id === id);
    if (!up) throw new Error("The upload is gone from the server. Start it again.");
    const done = (i: number) => up.files[i]?.received ?? 0;
    let sent = up.received;
    this.update(r, { sent });
    for (const [i, f] of r.files.entries()) {
      let offset = done(i);
      while (offset < f.file.size) {
        if (r.cancelled) return;
        const end = Math.min(offset + chunkSize, f.file.size);
        const got = await this.chunk(r, id, i, offset, f.file.slice(offset, end));
        sent += got - offset;
        offset = got;
        this.update(r, { sent, retrying: false });
      }
    }
  }

  /** Sends one chunk, retrying a dropped one; returns where the file's data now ends. */
  private async chunk(r: Running, id: string, index: number, offset: number, blob: Blob) {
    for (let attempt = 0; ; attempt++) {
      let res: Response | undefined;
      try {
        res = await fetch(
          `${urlBase()}/api/v1/uploads/${encodeURIComponent(id)}/files/${index}?offset=${offset}`,
          {
            method: "PUT",
            body: blob,
            credentials: "same-origin",
            headers: { "Content-Type": "application/octet-stream" },
          },
        );
      } catch {
        // The connection dropped: below, it's tried again.
      }
      if (res && (res.ok || res.status === 409)) {
        const body = (await res.json()) as { received: number };
        return body.received;
      }
      if (res && res.status !== 400 && res.status < 500) {
        const body = (await res.json().catch(() => undefined)) as { message?: string } | undefined;
        throw new Error(body?.message ?? `The server refused the upload (${res.status}).`);
      }
      const wait = retryWaits[attempt];
      if (wait === undefined || r.cancelled) {
        throw new Error("The connection to Umbra keeps dropping. Try again when it's back.");
      }
      this.update(r, { retrying: true });
      await new Promise((ok) => setTimeout(ok, wait * 1000));
    }
  }
}

/** An unfinished upload of these same files (paths and sizes) to the same place. */
async function findUnfinished(files: PickedFile[], category: string): Promise<Upload | undefined> {
  const list = await unwrap(api.GET("/uploads"));
  return list.find(
    (u) =>
      (u.category ?? "") === category &&
      u.files.length === files.length &&
      u.files.every((f, i) => f.path === files[i]?.path && f.size === files[i]?.file.size),
  );
}

function startUpload(files: PickedFile[], category: string) {
  return unwrap(
    api.POST("/uploads", {
      body: {
        ...(category ? { category } : {}),
        files: files.map((f) => ({ path: f.path, size: f.file.size })),
      },
    }),
  );
}

/** What went wrong, in words: a field's own message when there is one. */
export function problemText(err: unknown): string {
  if (err instanceof RequestError) {
    const first = Object.values(err.fields)[0];
    if (first) return first;
  }
  return errorText(err);
}

export const uploads = new Uploads();

/** The uploads this page is sending; re-renders when they change. */
export function useUploads(): UploadJob[] {
  return useSyncExternalStore(uploads.subscribe, uploads.getJobs, uploads.getJobs);
}

/** Where a made torrent's .torrent file downloads from. */
export function torrentFileHref(id: string) {
  return `${urlBase()}/api/v1/creations/${encodeURIComponent(id)}/torrent`;
}

/** Torrents being made that the open dialog is showing (it says how they end). */
export const shownInDialog = new Set<string>();

/**
 * Says when a torrent this page saw being made is done (with its .torrent
 * file a click away) or failed. A list that arrives finished (after a
 * reload) says nothing.
 */
export function useCreationToasts(creations: Creation[] | undefined) {
  const seen = useRef(new Map<string, Creation["state"]>());
  useEffect(() => {
    for (const c of creations ?? []) {
      const before = seen.current.get(c.id);
      seen.current.set(c.id, c.state);
      if (before !== "queued" && before !== "reading") continue;
      if (shownInDialog.has(c.id)) continue;
      if (c.state === "done") {
        toast.success(c.seeding ? `Made ${c.name}, and it's seeding` : `Made ${c.name}`, {
          action: {
            label: platform().shell ? "Save .torrent" : "Download .torrent",
            onClick: () =>
              platform().shell
                ? void saveFrom([torrentFileHref(c.id)], "made.torrent")
                : window.location.assign(torrentFileHref(c.id)),
          },
        });
      } else if (c.state === "failed") {
        toast.error(`Couldn't make ${c.name}: ${c.error ?? "see the log"}`);
      }
    }
  }, [creations]);
}

/** Whether a torrent is still being made. */
export function busy(c: Creation) {
  return c.state === "queued" || c.state === "reading";
}

/**
 * The note for the status bar while something is under way ("Creating a
 * torrent: 38%"), or none.
 */
export function workNote(jobs: UploadJob[], creations: Creation[] | undefined) {
  const up = jobs.find((j) => j.phase === "uploading");
  if (up) {
    const pct = up.total ? Math.floor((up.sent / up.total) * 100) : 0;
    return { label: `Uploading ${up.name}: ${pct}%`, creationId: undefined, jobKey: up.key };
  }
  const c = (creations ?? []).find(busy);
  if (c) {
    const pct = c.size ? Math.floor((c.read / c.size) * 100) : 0;
    return {
      label: c.state === "queued" ? "Creating a torrent: waiting" : `Creating a torrent: ${pct}%`,
      creationId: c.id,
      jobKey: undefined,
    };
  }
  return undefined;
}
