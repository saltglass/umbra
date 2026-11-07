import { useSyncExternalStore } from "react";
import { api, unwrap } from "@/api/client";
import type { components } from "@/api/schema";
import type { Torrent } from "@/lib/torrents";
import { urlBase } from "@/lib/utils";

type Snapshot = components["schemas"]["TorrentsSnapshot"];
type Delta = components["schemas"]["TorrentsDelta"];
export type Transfer = components["schemas"]["Transfer"];
export type Finished = components["schemas"]["TorrentFinished"];
export type Creation = components["schemas"]["Creation"];

/**
 * The live torrent list and totals, from GET /events (Server-Sent Events):
 * the whole list when the stream opens, then about once a second only the
 * torrents that changed. One stream for the whole page, opened while
 * anything uses it.
 *
 * A delta applies only on top of the version it follows (`from` = our
 * `rev`); one up to a version we already have is skipped (a new stream's
 * snapshot is followed by the change it took, sent to every stream);
 * otherwise something was missed, and the list is fetched again.
 */
export type FeedState = {
  /** Every torrent, keyed by hash. A new Map after each change. */
  torrents: Map<string, Torrent>;
  rev: number;
  /** Undefined until the first snapshot. */
  loaded: boolean;
  transfer?: Transfer;
  /** Torrents being made (Create torrent), once the server has sent them. */
  creations?: Creation[];
  /** live: the stream is open; reconnecting: it dropped and is retrying. */
  connection: "connecting" | "live" | "reconnecting";
};

type Listener = () => void;

class Feed {
  state: FeedState = { torrents: new Map(), rev: 0, loaded: false, connection: "connecting" };
  private listeners = new Set<Listener>();
  private finishedListeners = new Set<(f: Finished) => void>();
  private settingsListeners = new Set<(group: string) => void>();
  private source?: EventSource;
  private refetching = false;

  subscribe = (l: Listener) => {
    this.listeners.add(l);
    if (!this.source) this.open();
    return () => {
      this.listeners.delete(l);
      if (this.listeners.size === 0) this.close();
    };
  };

  getState = () => this.state;

  /** Called when a download finishes while the page is open. */
  onFinished(fn: (f: Finished) => void) {
    this.finishedListeners.add(fn);
    return () => {
      this.finishedListeners.delete(fn);
    };
  }

  /** Called when a settings group changes (to refetch it). */
  onSettingsChanged(fn: (group: string) => void) {
    this.settingsListeners.add(fn);
    return () => {
      this.settingsListeners.delete(fn);
    };
  }

  /** Puts the list of torrents being made in at once (after starting or removing one). */
  setCreations(list: Creation[]) {
    this.set({ creations: list });
  }

  /** Puts a torrent's new row in at once, before the next delta (after an action). */
  patch(rows: Torrent[]) {
    const next = new Map(this.state.torrents);
    for (const t of rows) next.set(t.hash, t);
    this.set({ torrents: next });
  }

  private set(change: Partial<FeedState>) {
    this.state = { ...this.state, ...change };
    for (const l of this.listeners) l();
  }

  private open() {
    // Not in every browser-like place (the tests' jsdom has none): the
    // list then stays empty.
    if (typeof EventSource === "undefined") return;
    const es = new EventSource(`${urlBase()}/api/v1/events`, { withCredentials: true });
    this.source = es;
    es.onopen = () => this.set({ connection: "live" });
    // The browser reconnects by itself; the server then sends a fresh
    // snapshot.
    es.onerror = () => this.set({ connection: "reconnecting" });
    es.addEventListener("torrents.snapshot", (e) =>
      this.snapshot(JSON.parse((e as MessageEvent).data)),
    );
    es.addEventListener("torrents.delta", (e) => this.delta(JSON.parse((e as MessageEvent).data)));
    es.addEventListener("transfer", (e) =>
      this.set({ transfer: JSON.parse((e as MessageEvent).data) }),
    );
    es.addEventListener("creations", (e) =>
      this.set({ creations: JSON.parse((e as MessageEvent).data) }),
    );
    es.addEventListener("torrent.finished", (e) => {
      const f = JSON.parse((e as MessageEvent).data) as Finished;
      for (const fn of this.finishedListeners) fn(f);
    });
    es.addEventListener("settings.changed", (e) => {
      const { group } = JSON.parse((e as MessageEvent).data) as { group: string };
      for (const fn of this.settingsListeners) fn(group);
    });
  }

  private close() {
    this.source?.close();
    this.source = undefined;
    this.state = { ...this.state, connection: "connecting" };
  }

  private snapshot(s: Snapshot) {
    this.set({ torrents: new Map(s.torrents.map((t) => [t.hash, t])), rev: s.rev, loaded: true });
  }

  private delta(d: Delta) {
    if (d.rev <= this.state.rev) return; // already in the list we have
    if (d.from !== this.state.rev) {
      void this.refetch();
      return;
    }
    const next = new Map(this.state.torrents);
    for (const t of d.changed) next.set(t.hash, t);
    for (const h of d.removed) next.delete(h);
    this.set({ torrents: next, rev: d.rev });
  }

  private async refetch() {
    if (this.refetching) return;
    this.refetching = true;
    try {
      this.snapshot(await unwrap(api.GET("/torrents")));
    } catch {
      // The stream's next snapshot (on reconnect) puts it right.
    } finally {
      this.refetching = false;
    }
  }
}

export const feed = new Feed();

/** The live feed's state; re-renders when it changes. */
export function useFeed(): FeedState {
  return useSyncExternalStore(feed.subscribe, feed.getState, feed.getState);
}

/** For tests: replaces the feed's state. */
export function setFeedForTest(state: Partial<FeedState>) {
  (feed as unknown as { set: (c: Partial<FeedState>) => void }).set(state);
}
