import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowDown, ArrowUp, Turtle } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import { toast } from "sonner";
import { api, unwrap } from "@/api/client";
import type { components } from "@/api/schema";
import { Dot } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Switch } from "@/components/ui/switch";
import { errorText, speedQuery, useSlowMode, vpnQuery } from "@/hooks/torrents";
import { heldWords } from "@/lib/held";
import { cn } from "@/lib/utils";

type Speed = components["schemas"]["SpeedSettings"];

/** Settings keep KB/s; the popover shows MB/s (1024 KB, as everywhere). */
const toMB = (kb: number) => (kb ? Math.round((kb / 1024) * 10) / 10 : undefined);
const toKB = (mb: string) => {
  const v = Number.parseFloat(mb.replace(",", "."));
  return Number.isFinite(v) && v > 0 ? Math.round(v * 1024) : 0;
};
const mbText = (kb: number) => (kb ? `${toMB(kb)} MB/s` : "no limit");

/**
 * Speed limits (the design's popover by the top bar's speeds): download
 * and upload in MB/s, empty for none, saved when a box is left or Enter
 * pressed; slow mode with its own limits.
 */
export function SpeedPopover({ trigger }: { trigger: ReactNode }) {
  const qc = useQueryClient();
  const { data } = useQuery(speedQuery);
  const slow = useSlowMode();
  const [down, setDown] = useState("");
  const [up, setUp] = useState("");
  useEffect(() => {
    if (!data) return;
    setDown(String(toMB(data.downloadLimitKBs) ?? ""));
    setUp(String(toMB(data.uploadLimitKBs) ?? ""));
  }, [data]);
  const save = useMutation({
    mutationFn: (next: Speed) => unwrap(api.PUT("/settings/speed", { body: next })),
    onSuccess: (saved) => qc.setQueryData(speedQuery.queryKey, saved),
    onError: (err) => toast.error(errorText(err)),
  });
  const commit = () => {
    if (!data) return;
    const d = toKB(down);
    const u = toKB(up);
    if (d !== data.downloadLimitKBs || u !== data.uploadLimitKBs) {
      save.mutate({ ...data, downloadLimitKBs: d, uploadLimitKBs: u });
    }
  };
  return (
    <Popover>
      <PopoverTrigger asChild>{trigger}</PopoverTrigger>
      <PopoverContent className="w-[330px] pb-3">
        <div className="mb-3 font-[650]">Speed limits</div>
        <form
          className="grid grid-cols-2 gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            commit();
          }}
        >
          <LimitBox
            id="speed-down"
            label="Download"
            icon={<ArrowDown className="size-3.5 text-down" aria-hidden="true" />}
            value={down}
            onChange={setDown}
            onCommit={commit}
          />
          <LimitBox
            id="speed-up"
            label="Upload"
            icon={<ArrowUp className="size-3.5 text-up" aria-hidden="true" />}
            value={up}
            onChange={setUp}
            onCommit={commit}
          />
          <button type="submit" hidden />
        </form>
        <p className="mt-2.5 mb-0 text-xs text-fg-3">
          Leave empty for no limit. Changes apply immediately.
        </p>
        <div className="mx-1 my-[5px] h-px bg-border" />
        <div className="flex items-center justify-between gap-2">
          <span className="flex min-w-0 items-center gap-2">
            <Turtle className="size-4 flex-none text-fg-2" aria-hidden="true" />
            <label htmlFor="speed-slow">Slow mode</label>
            {data && (
              <span className="truncate text-xs text-fg-3">
                {mbText(data.slowDownloadKBs)} down · {mbText(data.slowUploadKBs)} up
              </span>
            )}
          </span>
          <Switch
            id="speed-slow"
            checked={data?.slowMode ?? false}
            disabled={!slow.ready}
            onCheckedChange={slow.set}
          />
        </div>
        <Link
          to="/settings/speed"
          className="mt-2.5 block text-[12.5px] font-[550] text-accent-text no-underline hover:underline"
        >
          Schedule and more in Settings → Speed
        </Link>
      </PopoverContent>
    </Popover>
  );
}

function LimitBox({
  id,
  label,
  icon,
  value,
  onChange,
  onCommit,
}: {
  id: string;
  label: string;
  icon: ReactNode;
  value: string;
  onChange: (v: string) => void;
  onCommit: () => void;
}) {
  return (
    <div>
      <label
        htmlFor={id}
        className="mb-1.5 flex items-center gap-1 text-xs font-semibold text-fg-2"
      >
        {icon} {label}
      </label>
      <span className="flex items-center gap-1.5">
        <Input
          id={id}
          inputMode="decimal"
          value={value}
          placeholder="∞"
          onChange={(e) => onChange(e.target.value)}
          onBlur={onCommit}
          className="text-right tabular-nums"
        />
        <span className="text-fg-2">MB/s</span>
      </span>
    </div>
  );
}

const ago = (iso?: string) => {
  if (!iso) return "never";
  const s = Math.max(0, Math.round((Date.now() - new Date(iso).getTime()) / 1000));
  if (s < 60) return `${s} seconds ago`;
  const m = Math.round(s / 60);
  return m < 60 ? `${m} minutes ago` : `${Math.round(m / 60)} hours ago`;
};

/**
 * The VPN's details (the design's VPN popovers): when connected, the
 * address peers see, the real one (not exposed) and the last handshake;
 * when held (the VPN was removed, or none is set up yet), the choice to
 * add one or start without it.
 */
export function VpnPopover({ trigger }: { trigger: ReactNode }) {
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const { data: vpn } = useQuery({ ...vpnQuery, enabled: open });
  const check = useMutation({
    mutationFn: () => unwrap(api.GET("/vpn", { params: { query: { refresh: true } } })),
    onSuccess: (v) => qc.setQueryData(vpnQuery.queryKey, v),
    onError: (err) => toast.error(errorText(err)),
  });
  const startWithout = useMutation({
    mutationFn: () => unwrap(api.POST("/vpn/start-without")),
    onSuccess: () => {
      toast.success("Started without a VPN: peers now see your own address");
      void qc.invalidateQueries({ queryKey: vpnQuery.queryKey });
      setOpen(false);
    },
    onError: (err) => toast.error(errorText(err)),
  });
  const settingsLater = (
    <Button variant="ghost" asChild>
      <Link to="/settings/vpn" onClick={() => setOpen(false)}>
        VPN settings
      </Link>
    </Button>
  );
  const state = vpn?.state;
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>{trigger}</PopoverTrigger>
      <PopoverContent className="w-[300px]">
        {!vpn ? (
          <p className="m-0 text-fg-3">Loading…</p>
        ) : state === "connected" ? (
          <>
            <Head
              tone="ok"
              title="Connected"
              extra={(() => {
                const name = vpn.saved.find((p) => p.inUse)?.name ?? vpn.endpoint;
                return name ? `via ${name}` : undefined;
              })()}
            />
            <dl className="m-0 grid gap-[9px]">
              <Fact label="Public IP peers see">
                <span className="font-mono">
                  {vpn.vpnIp ?? (vpn.ipError ? "Couldn't check" : "Checking…")}
                </span>
              </Fact>
              <Fact label="Your real IP (not exposed)">
                <span className="font-mono text-fg-3">{vpn.realIp ?? "—"}</span>
              </Fact>
              <Fact label="Last handshake">{ago(vpn.lastHandshake)}</Fact>
              {vpn.forwardedPort ? (
                <Fact label="Forwarded port">
                  <span className="font-mono">{vpn.forwardedPort}</span>
                </Fact>
              ) : null}
            </dl>
            <div className="mt-3 flex gap-1.5">
              <Button onClick={() => check.mutate()} disabled={check.isPending}>
                Check again
              </Button>
              {settingsLater}
            </div>
          </>
        ) : state === "held" ? (
          <>
            <Head tone="bad" title={heldWords(vpn.heldReason).title} />
            <p className="m-0 text-[12.5px] leading-normal text-fg-2">
              {heldWords(vpn.heldReason).detail}
            </p>
            <div className="mt-3 flex gap-1.5">
              <Button variant="primary" asChild>
                <Link to="/settings/vpn" onClick={() => setOpen(false)}>
                  {vpn.heldReason === "vpnUnusable" ? "VPN settings" : "Upload a config"}
                </Link>
              </Button>
              {/* Not offered where it does nothing (a saved VPN that can't be used). */}
              {heldWords(vpn.heldReason).startWithout !== null && (
                <Button
                  variant="dangerGhost"
                  onClick={() => startWithout.mutate()}
                  disabled={startWithout.isPending}
                >
                  Start without VPN
                </Button>
              )}
            </div>
          </>
        ) : state === "none" ? (
          <>
            <Head tone="none" title="No VPN" />
            <p className="m-0 text-[12.5px] leading-normal text-fg-2">
              No VPN is set up, so your own IP address is visible to peers.
            </p>
            <div className="mt-3 flex gap-1.5">{settingsLater}</div>
          </>
        ) : (
          <>
            <Head
              tone={state === "connecting" ? "warn" : "bad"}
              title={state === "connecting" ? "Connecting…" : "VPN down"}
            />
            <p className="m-0 text-[12.5px] leading-normal text-fg-2">
              {vpn.message ??
                (state === "connecting"
                  ? "The tunnel is coming up. Nothing is sent until it is ready."
                  : "The kill switch has stopped every torrent until the VPN reconnects.")}
            </p>
            <div className="mt-3 flex gap-1.5">
              <Button onClick={() => check.mutate()} disabled={check.isPending}>
                Check again
              </Button>
              {settingsLater}
            </div>
          </>
        )}
      </PopoverContent>
    </Popover>
  );
}

function Head({
  tone,
  title,
  extra,
}: {
  tone: "ok" | "warn" | "bad" | "none";
  title: string;
  extra?: string;
}) {
  return (
    <div className="mb-2.5 flex items-center gap-2">
      <Dot tone={tone} />
      <b>{title}</b>
      <span className="flex-1" />
      {extra && <span className={cn("truncate text-xs text-fg-3")}>{extra}</span>}
    </div>
  );
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <dt className="mb-0.5 text-[11.5px] text-fg-3">{label}</dt>
      <dd className="m-0 font-medium">{children}</dd>
    </div>
  );
}
