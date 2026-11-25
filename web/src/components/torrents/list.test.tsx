import { render, renderHook, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { useStableOrder } from "@/hooks/stableOrder";
import { countAll, matches, parseFilter, sortTorrents, type Torrent } from "@/lib/torrents";
import { defaultColumns } from "./columns";
import { TorrentTable } from "./TorrentTable";

/** A made-up torrent; fields not given are plain defaults. */
// jsdom has no layout, so every size is 0 and the list would draw no
// rows. This gives every element 600 px each way (the virtualizer
// measures its scroll box by client size, rows by offset size) and
// returns the functions that undo it.
function giveElementsASize() {
  return (["offsetHeight", "offsetWidth", "clientHeight", "clientWidth"] as const).map((prop) => {
    const before = Object.getOwnPropertyDescriptor(HTMLElement.prototype, prop);
    Object.defineProperty(HTMLElement.prototype, prop, { configurable: true, get: () => 600 });
    return () => {
      if (before) Object.defineProperty(HTMLElement.prototype, prop, before);
      else delete (HTMLElement.prototype as unknown as Record<string, unknown>)[prop];
    };
  });
}

// A list whose ticks are kept in state, as the page keeps them; onTick
// hears each new set so a test can look at it.
function CheckHarness({
  rows,
  onFocus,
  onTick,
}: {
  rows: Torrent[];
  onFocus: (hash: string) => void;
  onTick: (ticked: Set<string>) => void;
}) {
  const [checked, setChecked] = useState(new Set<string>());
  onTick(checked);
  return (
    <TorrentTable
      rows={rows}
      visible={[{ id: "name" }]}
      sort={{ column: "name", desc: false }}
      onSort={() => {}}
      onResize={() => {}}
      checked={checked}
      onCheck={setChecked}
      onFocus={onFocus}
      onOpen={() => {}}
      onHover={() => {}}
    />
  );
}

function torrent(n: number, over: Partial<Torrent> = {}): Torrent {
  return {
    hash: n.toString(16).padStart(40, "0"),
    name: `Made.Up.${String(n).padStart(5, "0")}`,
    size: 1_000_000 * (n + 1),
    progress: (n % 10) / 10,
    state: "downloading",
    downSpeed: n * 100,
    upSpeed: 0,
    ratio: 0,
    category: n % 2 ? "movies" : "",
    tags: n % 3 ? [] : ["keep"],
    addedAt: new Date(2026, 9, 1 + (n % 28)).toISOString(),
    savePath: "/downloads",
    seeds: 0,
    seedsTotal: 0,
    peers: 0,
    peersTotal: 0,
    downloaded: 0,
    uploaded: 0,
    seedTimeSeconds: 0,
    tracker: "tracker.example",
    queuePosition: 0,
    ...over,
  };
}

describe("the torrent list", () => {
  it("draws only the rows on screen of 2,000, and sorts them quickly", () => {
    const rows = Array.from({ length: 2000 }, (_, i) => torrent(i));
    const start = performance.now();
    const sorted = sortTorrents(rows, { column: "downSpeed", desc: true });
    expect(performance.now() - start).toBeLessThan(100);
    expect(sorted[0]?.name).toBe("Made.Up.01999");

    render(
      <TorrentTable
        rows={sorted}
        visible={defaultColumns.map((id) => ({ id }))}
        sort={{ column: "downSpeed", desc: true }}
        onSort={() => {}}
        onResize={() => {}}
        checked={new Set()}
        onCheck={() => {}}
        onFocus={() => {}}
        onOpen={() => {}}
        onHover={() => {}}
      />,
    );
    const grid = screen.getByRole("grid", { name: "Torrents" });
    expect(grid).toHaveAttribute("aria-rowcount", "2001");
    // The header and a screenful plus the overscan: far from 2,000.
    expect(screen.getAllByRole("row").length).toBeLessThan(60);
  });

  it("filters by status, category, tag and name, and counts each", () => {
    const list = [
      torrent(1, { state: "seeding", progress: 1, category: "linux" }),
      torrent(2, { state: "checking", progress: 1 }),
      torrent(3, { state: "checking", progress: 0.5 }),
      torrent(4, { state: "error", error: "Tracker says this torrent is no longer registered" }),
      torrent(5, { state: "paused", tags: ["keep"] }),
      torrent(6, { state: "fetchingDetails", name: "ubuntu-26.04.iso" }),
    ];
    const c = countAll(list);
    expect(c.status).toEqual({
      all: 6,
      downloading: 2,
      seeding: 2,
      paused: 1,
      queued: 0,
      errors: 1,
    });
    expect(c.categories.get("linux")).toBe(1);
    expect(c.tags.get("keep")).toBeGreaterThanOrEqual(1);
    const names = (filter: string, q = "") =>
      list.filter((t) => matches(t, parseFilter(filter), q)).map((t) => t.name);
    expect(names("seeding")).toEqual(["Made.Up.00001", "Made.Up.00002"]);
    expect(names("category:linux")).toEqual(["Made.Up.00001"]);
    expect(names("all", "UBUNTU")).toEqual(["ubuntu-26.04.iso"]);
    expect(names("nonsense")).toHaveLength(6);
  });

  it("keeps rows in place while frozen, and re-sorts when it isn't or the sort changes", () => {
    const a = torrent(1, { downSpeed: 10 });
    const b = torrent(2, { downSpeed: 20 });
    const sorted = (list: Torrent[]) => sortTorrents(list, { column: "downSpeed", desc: true });
    const { result, rerender } = renderHook(
      ({ list, frozen, key }) => useStableOrder(list, frozen, key),
      {
        initialProps: { list: sorted([a, b]), frozen: true, key: "down" },
      },
    );
    expect(result.current.map((t) => t.name)).toEqual(["Made.Up.00002", "Made.Up.00001"]);

    // a overtakes b while the pointer is over the list: nothing moves; a
    // new torrent goes at the end.
    const a2 = { ...a, downSpeed: 99 };
    const c = torrent(3, { downSpeed: 50 });
    rerender({ list: sorted([a2, b, c]), frozen: true, key: "down" });
    expect(result.current.map((t) => t.name)).toEqual([
      "Made.Up.00002",
      "Made.Up.00001",
      "Made.Up.00003",
    ]);
    expect(result.current[1]?.downSpeed).toBe(99); // the row itself is the new one

    // The pointer leaves: the sort applies.
    rerender({ list: sorted([a2, b, c]), frozen: false, key: "down" });
    expect(result.current.map((t) => t.name)).toEqual([
      "Made.Up.00001",
      "Made.Up.00003",
      "Made.Up.00002",
    ]);

    // A header click applies at once, frozen or not.
    rerender({
      list: sortTorrents([a2, b, c], { column: "name", desc: false }),
      frozen: true,
      key: "name",
    });
    expect(result.current.map((t) => t.name)).toEqual([
      "Made.Up.00001",
      "Made.Up.00002",
      "Made.Up.00003",
    ]);
  });

  it("ticks a row only through its checkbox; clicking a row just shows it", async () => {
    const rows = [torrent(1), torrent(2), torrent(3), torrent(4)];
    const onFocus = vi.fn();
    let ticked = new Set<string>();
    const onTick = (now: Set<string>) => {
      ticked = now;
    };
    const sized = giveElementsASize();
    render(<CheckHarness rows={rows} onFocus={onFocus} onTick={onTick} />);
    const user = userEvent.setup();
    const name = (n: number) => `Made.Up.${String(n).padStart(5, "0")}`;
    const rowOf = async (n: number) =>
      (await screen.findByText(name(n))).closest("[role=row]") as HTMLElement;

    await user.click(await rowOf(2));
    expect(onFocus).toHaveBeenLastCalledWith(rows[1]?.hash);
    expect(ticked.size).toBe(0);
    await user.keyboard("{Shift>}");
    await user.click(await rowOf(4));
    await user.keyboard("{/Shift}");
    expect(ticked.size).toBe(0); // Shift-clicking a row doesn't tick either

    await user.click(screen.getByRole("checkbox", { name: `Select ${name(1)}` }));
    expect([...ticked]).toEqual([rows[0]?.hash]);
    await user.keyboard("{Shift>}");
    await user.click(screen.getByRole("checkbox", { name: `Select ${name(3)}` }));
    await user.keyboard("{/Shift}");
    expect([...ticked].sort()).toEqual([rows[0]?.hash, rows[1]?.hash, rows[2]?.hash].sort());
    await user.click(screen.getByRole("checkbox", { name: `Select ${name(2)}` }));
    expect(ticked.has(rows[1]?.hash ?? "")).toBe(false);
    for (const restore of sized) restore();
  });

  it("is one Tab stop: the shown row's checkbox, which Space ticks", async () => {
    const rows = [torrent(1), torrent(2), torrent(3)];
    const sized = giveElementsASize();
    const onCheck = vi.fn();
    render(
      <TorrentTable
        rows={rows}
        visible={[{ id: "name" }]}
        sort={{ column: "name", desc: false }}
        onSort={() => {}}
        onResize={() => {}}
        checked={new Set()}
        focused={rows[1]?.hash}
        onCheck={onCheck}
        onFocus={() => {}}
        onOpen={() => {}}
        onHover={() => {}}
      />,
    );
    const box = (n: number) =>
      screen.getByRole("checkbox", { name: `Select Made.Up.${String(n).padStart(5, "0")}` });
    await screen.findByText("Made.Up.00002");
    expect(box(1)).toHaveAttribute("tabindex", "-1");
    expect(box(2)).toHaveAttribute("tabindex", "0");
    expect(box(3)).toHaveAttribute("tabindex", "-1");
    box(2).focus();
    await userEvent.setup().keyboard(" ");
    expect(onCheck).toHaveBeenLastCalledWith(new Set([rows[1]?.hash]));
    for (const restore of sized) restore();
  });
});
