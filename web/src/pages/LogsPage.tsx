import { useQuery } from "@tanstack/react-query";
import { useVirtualizer } from "@tanstack/react-virtual";
import { Download, Layers, Search } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { api, unwrap } from "@/api/client";
import type { components } from "@/api/schema";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { saveFrom } from "@/hooks/files";
import { cn, urlBase } from "@/lib/utils";
import { platform } from "@/platform";

type Entry = components["schemas"]["LogEntry"];
type Level = Entry["level"];

/**
 * System → Logs (the design's Logs page): Umbra's recent lines (the last
 * 5,000, kept on the server with secrets hidden), filtered by level, torrent
 * and text, with new lines arriving live and a download of what's shown.
 *
 * The level buttons pick the least serious level shown: Warning shows
 * warnings and errors. Only the lines on screen are drawn.
 */
const levels: { id: Level; label: string; dot: string; text: string }[] = [
  { id: "info", label: "Info", dot: "bg-info", text: "text-info" },
  { id: "warning", label: "Warning", dot: "bg-warn", text: "text-warn" },
  { id: "error", label: "Error", dot: "bg-bad", text: "text-bad" },
];
const allTorrents = "__all__";
const rowHeight = 21;
const keep = 5000;

const time = new Intl.DateTimeFormat(undefined, {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hourCycle: "h23",
});
const full = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "medium" });

export function LogsPage() {
  const searchId = useId();
  const [min, setMin] = useState<Level>("info");
  const [torrent, setTorrent] = useState(allTorrents);
  const [text, setText] = useState("");
  const [q, setQ] = useState("");
  const [follow, setFollow] = useState(true);
  useEffect(() => {
    const t = setTimeout(() => setQ(text.trim()), 300);
    return () => clearTimeout(t);
  }, [text]);

  const shown = levels.slice(levels.findIndex((l) => l.id === min)).map((l) => l.id);
  const params = {
    levels: shown.join(","),
    ...(torrent !== allTorrents ? { torrent } : {}),
    ...(q ? { q } : {}),
  };
  const page = useQuery({
    queryKey: ["logs", params],
    queryFn: () => unwrap(api.GET("/logs", { params: { query: { ...params, limit: 2000 } } })),
  });

  // The page's lines, then the live ones that match.
  const [live, setLive] = useState<Entry[]>([]);
  const first = page.data?.entries;
  const lastSeq = first?.at(-1)?.seq ?? 0;
  const matchRef = useRef<(e: Entry) => boolean>(() => true);
  matchRef.current = (e) =>
    shown.includes(e.level) &&
    (torrent === allTorrents || e.torrent === torrent) &&
    (!q ||
      [e.message, e.source, ...e.attrs.map((a) => a.value)].some((v) =>
        v.toLowerCase().includes(q.toLowerCase()),
      ));
  useEffect(() => {
    if (!page.data || typeof EventSource === "undefined") return;
    setLive([]);
    const es = new EventSource(`${urlBase()}/api/v1/logs/stream?after=${lastSeq}`, {
      withCredentials: true,
    });
    es.addEventListener("log", (ev) => {
      const e = JSON.parse((ev as MessageEvent).data) as Entry;
      if (matchRef.current(e)) setLive((l) => [...l, e].slice(-keep));
    });
    return () => es.close();
  }, [page.data, lastSeq]);
  const entries = useMemo(() => [...(first ?? []), ...live].slice(-keep), [first, live]);

  const counts = useMemo(() => {
    const c = { ...(page.data?.counts ?? { info: 0, warning: 0, error: 0 }) };
    for (const e of live) c[e.level]++;
    return c;
  }, [page.data, live]);

  const scrollRef = useRef<HTMLDivElement>(null);
  const v = useVirtualizer({
    count: entries.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => rowHeight,
    overscan: 30,
  });
  useEffect(() => {
    if (follow && entries.length) v.scrollToIndex(entries.length - 1, { align: "end" });
  }, [follow, entries.length, v]);

  const href = `${urlBase()}/api/v1/logs/download?${new URLSearchParams(params as Record<string, string>)}`;
  return (
    <main className="flex min-w-0 flex-1 flex-col gap-3.5 px-4 pt-7 pb-5 sm:px-10">
      <div className="flex flex-wrap items-end gap-4">
        <div className="min-w-0 flex-1">
          <div className="pb-0.5 text-[11px] font-semibold tracking-[0.06em] text-fg-3 uppercase">
            System
          </div>
          <h1 className="m-0 font-display text-[24px] font-semibold tracking-[-0.015em]">Logs</h1>
        </div>
        {platform().shell ? (
          <Button onClick={() => void saveFrom([href], "umbra.log")}>
            <Download aria-hidden="true" />
            Save
          </Button>
        ) : (
          <Button asChild>
            <a href={href} download className="no-underline">
              <Download aria-hidden="true" />
              Download
            </a>
          </Button>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-2.5">
        <fieldset className="m-0 flex gap-1 rounded-md border border-border-2 bg-panel-2 p-[3px]">
          <legend className="sr-only">Show from level</legend>
          {levels.map((l) => (
            <button
              key={l.id}
              type="button"
              aria-pressed={min === l.id}
              onClick={() => setMin(l.id)}
              className={cn(
                "inline-flex h-[26px] cursor-pointer items-center gap-1.5 rounded-sm border border-transparent bg-transparent px-2.5 font-medium text-fg-2 hover:bg-hover",
                min === l.id && "bg-sel text-fg",
              )}
            >
              <span className={cn("size-2 rounded-full", l.dot)} aria-hidden="true" />
              {l.label}
              <span className="text-fg-3 tabular-nums">{counts[l.id].toLocaleString()}</span>
            </button>
          ))}
        </fieldset>
        <Select value={torrent} onValueChange={setTorrent}>
          <SelectTrigger className="w-[260px]" aria-label="Torrent">
            <span className="flex min-w-0 items-center gap-2">
              <Layers className="size-3.5 flex-none text-fg-3" aria-hidden="true" />
              <SelectValue />
            </span>
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={allTorrents}>All torrents</SelectItem>
            {(page.data?.torrents ?? []).map((t) => (
              <SelectItem key={t} value={t}>
                {t}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <div className="relative w-[280px] max-w-full">
          <Search className="absolute top-2 left-2.5 size-4 text-fg-3" aria-hidden="true" />
          <label htmlFor={searchId} className="sr-only">
            Search logs
          </label>
          <input
            id={searchId}
            type="search"
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder="Search logs"
            className="h-8 w-full rounded-sm border border-border-2 bg-panel-2 pr-2.5 pl-8 text-[13px] text-fg outline-none placeholder:text-fg-3 focus:border-accent focus:shadow-[0_0_0_3px_var(--focus-ring)]"
          />
        </div>
        <span className="flex-1" />
        <span className="flex items-center gap-2">
          <label htmlFor={`${searchId}-follow`} className="text-fg-2">
            Auto-scroll
          </label>
          <Switch id={`${searchId}-follow`} checked={follow} onCheckedChange={setFollow} />
        </span>
      </div>
      <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border border-border bg-panel">
        <div className="grid grid-cols-[62px_58px_1fr] gap-2.5 md:grid-cols-[90px_64px_190px_1fr] md:gap-3 border-b border-border px-3.5 py-2 text-[11.5px] font-semibold text-fg-3 xl:grid-cols-[150px_64px_190px_1fr]">
          <span>Time</span>
          <span>Level</span>
          <span className="hidden md:block">Source</span>
          <span>Message</span>
        </div>
        <div
          ref={scrollRef}
          role="log"
          aria-label="Log lines"
          aria-live="off"
          className="relative min-h-0 flex-1 overflow-auto"
          onWheel={(e) => e.deltaY < 0 && follow && setFollow(false)}
        >
          {entries.length === 0 && (
            <p className="m-0 py-10 text-center text-fg-3">
              {page.isLoading ? "Loading…" : "No lines match."}
            </p>
          )}
          <div style={{ height: v.getTotalSize() }} className="relative">
            {v.getVirtualItems().map((it) => {
              const e = entries[it.index];
              if (!e) return null;
              const look = levels.find((l) => l.id === e.level);
              const d = new Date(e.time);
              return (
                <div
                  key={e.seq}
                  className={cn(
                    "absolute top-0 left-0 grid w-full grid-cols-[62px_58px_1fr] gap-2.5 md:grid-cols-[90px_64px_190px_1fr] md:gap-3 px-3.5 font-mono text-xs leading-[1.7] hover:bg-hover xl:grid-cols-[150px_64px_190px_1fr]",
                    e.level === "error" && "bg-bad-bg",
                  )}
                  style={{ height: rowHeight, transform: `translateY(${it.start}px)` }}
                >
                  <span className="text-fg-3" title={full.format(d)}>
                    {time.format(d)}
                  </span>
                  <span className={look?.text}>{e.level.toUpperCase()}</span>
                  <span className="hidden truncate text-fg-2 md:block" title={e.source}>
                    {e.source}
                  </span>
                  <span
                    className="truncate"
                    title={[e.source, e.message, ...e.attrs.map((a) => `${a.key}=${a.value}`)].join(
                      " ",
                    )}
                  >
                    {e.message}
                    {e.attrs.map((a) => (
                      <span key={a.key} className="text-fg-3">
                        {" "}
                        {a.key}={a.value}
                      </span>
                    ))}
                  </span>
                </div>
              );
            })}
          </div>
        </div>
      </div>
    </main>
  );
}
