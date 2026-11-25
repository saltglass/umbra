import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { countAll, type Torrent } from "@/lib/torrents";
import { PhoneDetail } from "./PhoneDetail";
import { FilterChips, TorrentCards } from "./PhoneList";

function torrent(n: number, over: Partial<Torrent> = {}): Torrent {
  return {
    hash: n.toString(16).padStart(40, "0"),
    name: `Made.Up.${n}`,
    size: 1024 ** 3,
    progress: 0.5,
    state: "downloading",
    downSpeed: 0,
    upSpeed: 0,
    ratio: 0,
    category: n % 2 ? "movies" : "",
    tags: [],
    addedAt: new Date().toISOString(),
    savePath: "/downloads",
    seeds: 0,
    seedsTotal: 0,
    peers: 0,
    peersTotal: 0,
    downloaded: 0,
    uploaded: 0,
    seedTimeSeconds: 0,
    queuePosition: 0,
    ...over,
  };
}

function wrapper({ children }: { children: ReactNode }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

// The cards' virtualizer measures sizes, which jsdom leaves at 0: its
// scroll box by client size, each card by offset size.
beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(600);
  vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(400);
  vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(600);
  vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(400);
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("the phone's list", () => {
  it("shows Queued and Errors chips only when there are some", async () => {
    const onFilter = vi.fn();
    const list = [torrent(1), torrent(2, { state: "seeding", progress: 1 })];
    const { rerender } = render(
      <FilterChips
        counts={countAll(list)}
        filter={{ kind: "status", status: "all" }}
        onFilter={onFilter}
      />,
    );
    expect(screen.getByRole("button", { name: /^All/ })).toHaveAttribute("aria-pressed", "true");
    expect(screen.queryByRole("button", { name: /^Errors/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /^Queued/ })).toBeNull();
    await userEvent.setup().click(screen.getByRole("button", { name: /^movies/ }));
    expect(onFilter).toHaveBeenCalledWith({ kind: "category", value: "movies" });

    const broken = [...list, torrent(3, { state: "error", error: "Tracker says no" })];
    rerender(
      <FilterChips
        counts={countAll(broken)}
        filter={{ kind: "status", status: "all" }}
        onFilter={onFilter}
      />,
    );
    expect(screen.getByRole("button", { name: "Errors (1)" })).toBeInTheDocument();
  });

  it("opens a torrent when its card is tapped, and shows why it failed", async () => {
    const onOpen = vi.fn();
    const rows = [torrent(1), torrent(2, { state: "error", error: "Tracker says no" })];
    render(<TorrentCards rows={rows} onOpen={onOpen} />);
    expect(screen.getByText("Tracker says no")).toBeInTheDocument();
    await userEvent.setup().click(screen.getByText("Made.Up.1"));
    expect(onOpen).toHaveBeenCalledWith(rows[0]?.hash);
  });
});

describe("the phone's torrent screen", () => {
  const props = {
    tab: "general" as const,
    onTab: () => {},
    categories: [],
    tags: [],
    onMove: () => {},
    onEditTags: () => {},
    onLimits: () => {},
  };

  it("offers Resume for a paused torrent and Pause for a running one, and goes back", async () => {
    vi.stubGlobal("fetch", async () => new Response("{}", { status: 200 }));
    const onBack = vi.fn();
    const onRemove = vi.fn();
    const { rerender } = render(
      <PhoneDetail
        t={torrent(1, { state: "paused" })}
        onBack={onBack}
        onRemove={onRemove}
        {...props}
      />,
      { wrapper },
    );
    expect(screen.getByRole("heading", { name: "Made.Up.1" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Resume" })).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Remove" }));
    expect(onRemove).toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Back to list" }));
    expect(onBack).toHaveBeenCalled();

    rerender(<PhoneDetail t={torrent(1)} onBack={onBack} onRemove={onRemove} {...props} />);
    expect(screen.getByRole("button", { name: "Pause" })).toBeInTheDocument();
    expect(screen.getByText(/50% · 512 MB of 1.0 GB/)).toBeInTheDocument();
  });
});
