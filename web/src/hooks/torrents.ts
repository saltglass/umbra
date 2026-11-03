import { queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { api, RequestError, unwrap } from "@/api/client";
import type { components } from "@/api/schema";

type Action = components["schemas"]["TorrentAction"]["action"];
export type FilePriority = components["schemas"]["FilePriority"];

/** The detail panel's calls (GET /torrents/{hash}/...). */
export const trackersQuery = (hash: string) =>
  queryOptions({
    queryKey: ["torrent", hash, "trackers"],
    queryFn: () => unwrap(api.GET("/torrents/{hash}/trackers", { params: { path: { hash } } })),
    // Asked again while the tab is open: announces change it.
    refetchInterval: 5000,
  });

export const peersQuery = (hash: string) =>
  queryOptions({
    queryKey: ["torrent", hash, "peers"],
    queryFn: () => unwrap(api.GET("/torrents/{hash}/peers", { params: { path: { hash } } })),
    refetchInterval: 2000,
  });

/** A torrent's own limits and the ones in force (the Limits dialog, General). */
export const limitsQuery = (hash: string) =>
  queryOptions({
    queryKey: ["torrent", hash, "limits"],
    queryFn: () => unwrap(api.GET("/torrents/{hash}/limits", { params: { path: { hash } } })),
  });

/** Settings → Seeding, which a torrent's goals follow last. */
export const seedingQuery = queryOptions({
  queryKey: ["settings", "seeding"],
  queryFn: () => unwrap(api.GET("/settings/seeding")),
});

export const filesQuery = (hash: string) =>
  queryOptions({
    queryKey: ["torrent", hash, "files"],
    queryFn: () => unwrap(api.GET("/torrents/{hash}/files", { params: { path: { hash } } })),
    refetchInterval: 3000,
  });

/** An error in words, for a toast. */
export function errorText(err: unknown): string {
  if (err instanceof RequestError) return err.message;
  return "Umbra didn't answer. Is it running?";
}

/** Pause, resume, force start, recheck, reannounce, queue moves. */
export function useTorrentAction() {
  return useMutation({
    mutationFn: ({ action, hashes }: { action: Action; hashes: string[] }) =>
      unwrap(api.POST("/torrents/actions", { body: { action, hashes } })),
    onError: (err) => toast.error(errorText(err)),
  });
}

export function useSetFilePriorities(hash: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (files: { index: number; priority: FilePriority }[]) =>
      unwrap(api.PUT("/torrents/{hash}/files", { params: { path: { hash } }, body: { files } })),
    onError: (err) => toast.error(errorText(err)),
    onSettled: () => qc.invalidateQueries({ queryKey: ["torrent", hash, "files"] }),
  });
}

export function useEditTrackers(hash: string) {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: ["torrent", hash, "trackers"] });
  const replace = useMutation({
    mutationFn: (tiers: string[][]) =>
      unwrap(api.PUT("/torrents/{hash}/trackers", { params: { path: { hash } }, body: { tiers } })),
    onSettled: done,
  });
  const add = useMutation({
    mutationFn: (urls: string[]) =>
      unwrap(api.POST("/torrents/{hash}/trackers", { params: { path: { hash } }, body: { urls } })),
    onSettled: done,
  });
  return { replace, add };
}

// ---- the top bar's settings

export const speedQuery = queryOptions({
  queryKey: ["settings", "speed"],
  queryFn: () => unwrap(api.GET("/settings/speed")),
});

/** Turns slow mode (the alternative speed limits) on or off. */
export function useSlowMode() {
  const qc = useQueryClient();
  const { data } = useQuery(speedQuery);
  const save = useMutation({
    mutationFn: (on: boolean) => {
      if (!data) throw new Error("not loaded");
      return unwrap(api.PUT("/settings/speed", { body: { ...data, slowMode: on } }));
    },
    onSuccess: (saved) => qc.setQueryData(speedQuery.queryKey, saved),
    onError: (err) => toast.error(errorText(err)),
  });
  return { ready: !!data, set: (on: boolean) => save.mutate(on) };
}

export const vpnQuery = queryOptions({
  queryKey: ["vpn"],
  queryFn: () => unwrap(api.GET("/vpn")),
  refetchInterval: 60_000,
});
