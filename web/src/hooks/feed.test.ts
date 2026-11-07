import { afterEach, describe, expect, it, vi } from "vitest";
import type { Torrent } from "@/lib/torrents";
import { feed } from "./feed";

// A stand-in for the browser's EventSource: the test sends its events.
class FakeEventSource {
  static last?: FakeEventSource;
  onopen?: () => void;
  onerror?: () => void;
  private handlers = new Map<string, (e: MessageEvent) => void>();
  constructor() {
    FakeEventSource.last = this;
  }
  addEventListener(type: string, fn: (e: MessageEvent) => void) {
    this.handlers.set(type, fn);
  }
  close() {}
  send(type: string, data: unknown) {
    this.handlers.get(type)?.({ data: JSON.stringify(data) } as MessageEvent);
  }
}

const row = (hash: string, name: string) => ({ hash, name }) as unknown as Torrent;

afterEach(() => vi.unstubAllGlobals());

describe("the live list", () => {
  // The server sends a new stream its snapshot, then the change that
  // snapshot took (to every stream), which is already in it.
  it("skips a delta it already has and applies the next", () => {
    vi.stubGlobal("EventSource", FakeEventSource);
    const fetched = vi.fn();
    vi.stubGlobal("fetch", fetched);
    const stop = feed.subscribe(() => {});
    const es = FakeEventSource.last as FakeEventSource;

    es.send("torrents.snapshot", { rev: 1, torrents: [row("a", "new")] });
    es.send("torrents.delta", { from: 0, rev: 1, changed: [row("a", "old")], removed: [] });
    expect(feed.getState().rev).toBe(1);
    expect(feed.getState().torrents.get("a")?.name).toBe("new");
    expect(fetched).not.toHaveBeenCalled();

    es.send("torrents.delta", { from: 1, rev: 2, changed: [row("a", "newer")], removed: [] });
    expect(feed.getState().rev).toBe(2);
    expect(feed.getState().torrents.get("a")?.name).toBe("newer");
    stop();
  });
});
