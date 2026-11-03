import { useMutation } from "@tanstack/react-query";
import { toast } from "sonner";
import { api, unwrap } from "@/api/client";
import type { Torrent } from "@/lib/torrents";
import { errorText } from "./torrents";

/**
 * The everyday actions, each with a toast, and Undo for the ones that can
 * be undone (pause, resume, category, tags: docs/ui-plan.md). Never for
 * remove.
 */
const plural = (n: number, one: string) => (n === 1 ? `1 ${one}` : `${n} ${one}s`);

async function action(act: "pause" | "resume", hashes: string[]) {
  await unwrap(api.POST("/torrents/actions", { body: { action: act, hashes } }));
}

async function setCategory(hashes: string[], category: string) {
  await unwrap(api.PUT("/torrents/category", { body: { hashes, category } }));
}

async function setTags(hashes: string[], add: string[], remove: string[]) {
  await unwrap(api.PUT("/torrents/tags", { body: { hashes, add, remove } }));
}

/** Fails loudly in a toast; Undo's own failure too. */
async function undoable(run: () => Promise<void>, done: string, undo: () => Promise<void>) {
  try {
    await run();
  } catch (err) {
    toast.error(errorText(err));
    return;
  }
  toast.success(done, {
    action: {
      label: "Undo",
      onClick: () => {
        undo().catch((err) => toast.error(errorText(err)));
      },
    },
  });
}

export function useActions() {
  const m = useMutation({ mutationFn: (f: () => Promise<void>) => f() });
  return {
    /** Pauses them; Undo resumes the ones that weren't paused already. */
    pause: (ts: Torrent[]) => {
      const running = ts.filter((t) => t.state !== "paused").map((t) => t.hash);
      return m.mutate(() =>
        undoable(
          () =>
            action(
              "pause",
              ts.map((t) => t.hash),
            ),
          `Paused ${plural(ts.length, "torrent")}`,
          () => (running.length ? action("resume", running) : Promise.resolve()),
        ),
      );
    },
    resume: (ts: Torrent[]) => {
      const paused = ts.filter((t) => t.state === "paused").map((t) => t.hash);
      return m.mutate(() =>
        undoable(
          () =>
            action(
              "resume",
              ts.map((t) => t.hash),
            ),
          `Resumed ${plural(ts.length, "torrent")}`,
          () => (paused.length ? action("pause", paused) : Promise.resolve()),
        ),
      );
    },
    /** Undo puts back each torrent's own category. */
    setCategory: (ts: Torrent[], category: string) => {
      const before = new Map<string, string[]>();
      for (const t of ts) before.set(t.category, [...(before.get(t.category) ?? []), t.hash]);
      return m.mutate(() =>
        undoable(
          () =>
            setCategory(
              ts.map((t) => t.hash),
              category,
            ),
          category ? `Category set to ${category}` : "Category removed",
          async () => {
            for (const [cat, hashes] of before) await setCategory(hashes, cat);
          },
        ),
      );
    },
    /** Adds and removes tags; Undo takes back only what changed. */
    setTags: (ts: Torrent[], add: string[], remove: string[]) => {
      const added = new Map<string, string[]>();
      const removed = new Map<string, string[]>();
      for (const t of ts) {
        for (const tag of add)
          if (!t.tags.includes(tag)) added.set(tag, [...(added.get(tag) ?? []), t.hash]);
        for (const tag of remove)
          if (t.tags.includes(tag)) removed.set(tag, [...(removed.get(tag) ?? []), t.hash]);
      }
      const words = [
        add.length && `added ${add.join(", ")}`,
        remove.length && `removed ${remove.join(", ")}`,
      ]
        .filter(Boolean)
        .join("; ");
      return m.mutate(() =>
        undoable(
          () =>
            setTags(
              ts.map((t) => t.hash),
              add,
              remove,
            ),
          `Tags ${words}`,
          async () => {
            for (const [tag, hashes] of added) await setTags(hashes, [], [tag]);
            for (const [tag, hashes] of removed) await setTags(hashes, [tag], []);
          },
        ),
      );
    },
  };
}
