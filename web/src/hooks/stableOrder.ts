import { useRef } from "react";
import type { Torrent } from "@/lib/torrents";

/**
 * The rows in sorted order, except while frozen: then rows keep the order
 * they had, new ones go at the end, and gone ones drop out. A new sort key
 * (a header click) applies at once.
 */
export function useStableOrder(sorted: Torrent[], frozen: boolean, sortKey: string): Torrent[] {
  const last = useRef<{ order: string[]; key: string }>({ order: [], key: sortKey });
  if (!frozen || last.current.key !== sortKey) {
    last.current = { order: sorted.map((t) => t.hash), key: sortKey };
    return sorted;
  }
  const byHash = new Map(sorted.map((t) => [t.hash, t]));
  const kept = last.current.order.filter((h) => byHash.has(h));
  const known = new Set(kept);
  const order = [...kept, ...sorted.filter((t) => !known.has(t.hash)).map((t) => t.hash)];
  last.current = { order, key: sortKey };
  return order.map((h) => byHash.get(h) as Torrent);
}
