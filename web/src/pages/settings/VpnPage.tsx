import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { FileText, RefreshCw, ShieldCheck, Upload } from "lucide-react";
import { useRef, useState } from "react";
import { toast } from "sonner";
import { api, RequestError, unwrap } from "@/api/client";
import { NumberBox, Row, Section, SettingsPage, useIds } from "@/components/settings/parts";
import { Badge, Dot } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogBody,
  DialogClose,
  DialogContent,
  DialogFooter,
  DialogHeader,
} from "@/components/ui/dialog";
import { Notice } from "@/components/ui/notice";
import { useFeed } from "@/hooks/feed";
import { errorText, vpnQuery } from "@/hooks/torrents";
import { cn } from "@/lib/utils";

/** "3 days 4 hours", "12 seconds". */
function span(iso?: string): string {
  if (!iso) return "";
  let s = Math.max(0, Math.round((Date.now() - new Date(iso).getTime()) / 1000));
  if (s < 60) return `${s} seconds`;
  const d = Math.floor(s / 86400);
  s -= d * 86400;
  const h = Math.floor(s / 3600);
  const m = Math.floor((s - h * 3600) / 60);
  if (d) return `${d} ${d === 1 ? "day" : "days"} ${h} ${h === 1 ? "hour" : "hours"}`;
  if (h) return `${h} ${h === 1 ? "hour" : "hours"} ${m} min`;
  return `${m} ${m === 1 ? "minute" : "minutes"}`;
}

const looks = {
  connected: { tone: "ok", title: "Connected" },
  connecting: { tone: "warn", title: "Connecting…" },
  down: { tone: "bad", title: "VPN down" },
  held: { tone: "bad", title: "Held: VPN removed" },
  none: { tone: "none", title: "No VPN" },
} as const;

/**
 * Settings → VPN (the design's VPN page): the tunnel's state and the
 * addresses, the WireGuard config (its private key is stored encrypted
 * and never shown), the kill switch (always on), and "Start without VPN"
 * when torrents are held.
 */
export function VpnPage() {
  const qc = useQueryClient();
  const { data: vpn } = useQuery({ ...vpnQuery, refetchInterval: 10_000 });
  const [confirmRemove, setConfirmRemove] = useState(false);
  const [uploadError, setUploadError] = useState<string>();
  const fileRef = useRef<HTMLInputElement>(null);
  const refresh = () => qc.invalidateQueries({ queryKey: vpnQuery.queryKey });

  const check = useMutation({
    mutationFn: () => unwrap(api.GET("/vpn", { params: { query: { refresh: true } } })),
    onSuccess: (v) => qc.setQueryData(vpnQuery.queryKey, v),
    onError: (err) => toast.error(errorText(err)),
  });
  const upload = useMutation({
    mutationFn: (config: string) => unwrap(api.PUT("/vpn/config", { body: { config } })),
    onSuccess: () => {
      setUploadError(undefined);
      toast.success("VPN config saved; connecting");
      void refresh();
    },
    onError: (err) =>
      setUploadError(
        err instanceof RequestError ? (err.fields.config ?? err.message) : errorText(err),
      ),
  });
  const remove = useMutation({
    mutationFn: () => unwrap(api.DELETE("/vpn/config")),
    onSuccess: () => {
      setConfirmRemove(false);
      toast.success("VPN removed; torrents are held until you choose what to do");
      void refresh();
    },
    onError: (err) => toast.error(errorText(err)),
  });
  const startWithout = useMutation({
    mutationFn: () => unwrap(api.POST("/vpn/start-without")),
    onSuccess: () => {
      toast.success("Started without a VPN: peers now see your own address");
      void refresh();
    },
    onError: (err) => toast.error(errorText(err)),
  });
  const readFile = async (f: File | undefined) => {
    if (!f) return;
    upload.mutate(await f.text());
  };

  const state = vpn?.state ?? "none";
  const look = looks[state];
  return (
    <SettingsPage
      title="VPN"
      lead="All torrent traffic goes through a WireGuard tunnel. If the tunnel drops, torrents stop. Nothing falls back to your normal connection."
    >
      <Section className="pb-1">
        <div className="flex flex-wrap items-center gap-3 px-[18px] pt-4 pb-1.5">
          <Dot tone={look.tone} className="size-[11px]" />
          <div className="min-w-0 flex-1">
            <div className="text-base font-[650]">{vpn ? look.title : "Loading…"}</div>
            <div className="text-[12.5px] text-fg-2">
              {state === "connected" && vpn?.since
                ? `Tunnel up for ${span(vpn.since)}`
                : (vpn?.message ??
                  vpn?.problem ??
                  (state === "none"
                    ? "No VPN is set up, so your own IP address is visible to peers."
                    : ""))}
            </div>
          </div>
          {vpn?.configured && (
            <Button onClick={() => check.mutate()} disabled={check.isPending}>
              <RefreshCw aria-hidden="true" />
              Check again
            </Button>
          )}
        </div>
        {vpn?.configured && (
          <dl className="m-0 grid grid-cols-1 gap-x-6 gap-y-3 px-[18px] pt-3 pb-4 sm:grid-cols-3">
            <Fact label="Public IP peers see">
              <span className="font-mono text-sm">
                {vpn.vpnIp ?? (vpn.ipError ? "Couldn't check" : "—")}
              </span>
            </Fact>
            <Fact label="Your real IP">
              <span className="font-mono text-sm text-fg-3">
                {vpn.realIp ?? "—"} <span className="font-sans text-xs">(hidden)</span>
              </span>
            </Fact>
            <Fact label="Last handshake">
              {vpn.lastHandshake ? `${span(vpn.lastHandshake)} ago` : "Not yet"}
            </Fact>
          </dl>
        )}
        {vpn?.ipError && (
          <div className="px-[18px] pb-3">
            <Notice tone="warn">{vpn.ipError}</Notice>
          </div>
        )}
      </Section>

      <Section
        title="WireGuard config"
        description="Upload the .conf file from your VPN provider. The private key is stored encrypted and is never shown again."
      >
        {vpn?.configured && (
          <Row
            label={
              <span className="flex items-center gap-3">
                <FileText className="size-4 flex-none text-fg-3" aria-hidden="true" />
                <span className="min-w-0">
                  <span className="block truncate font-mono text-[13px]">
                    {vpn.endpoint ?? "WireGuard"}
                  </span>
                  <span className="mt-px block truncate text-[12.5px] font-normal text-fg-3">
                    {[
                      vpn.tunnelAddresses?.join(", "),
                      vpn.publicKey && `public key ${vpn.publicKey}`,
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </span>
                </span>
              </span>
            }
          >
            <Button variant="dangerGhost" onClick={() => setConfirmRemove(true)}>
              Remove
            </Button>
          </Row>
        )}
        <div className="px-[18px] pb-4">
          <button
            type="button"
            onClick={() => fileRef.current?.click()}
            onDragOver={(e) => e.preventDefault()}
            onDrop={(e) => {
              e.preventDefault();
              void readFile(e.dataTransfer.files[0]);
            }}
            className="flex h-[74px] w-full cursor-pointer items-center justify-center gap-2.5 rounded-md border-[1.5px] border-dashed border-border-2 bg-panel-2 text-fg-2"
          >
            <Upload className="size-5" aria-hidden="true" />
            <span>
              {vpn?.configured
                ? "Drop a new .conf here to replace it, or "
                : "Drop your .conf here, or "}
              <span className="font-[550] text-accent-text">choose a file</span>
            </span>
          </button>
          <input
            ref={fileRef}
            type="file"
            accept=".conf,text/plain"
            hidden
            onChange={(e) => void readFile(e.target.files?.[0])}
          />
          {uploadError && (
            <p role="alert" className="mt-2 mb-0 text-[12.5px] text-bad">
              {uploadError}
            </p>
          )}
        </div>
      </Section>

      {vpn?.configured && <PortForwarding port={vpn.forwardedPort} onSaved={refresh} />}

      <Section
        title={
          <>
            <ShieldCheck className="size-4" aria-hidden="true" />
            Kill switch <Badge tone="ok">Always on</Badge>
          </>
        }
      >
        <p className="m-0 px-[18px] pt-0.5 pb-3.5 text-[12.5px] leading-[1.55] text-fg-2">
          Torrent traffic can only leave through the VPN. If the connection drops, Umbra stops every
          torrent straight away and shows a banner until it is back. There is no setting to turn
          this off.
        </p>
      </Section>

      {state === "held" && (
        <Section className={cn("border-dashed bg-transparent")}>
          <div className="flex flex-col gap-3 px-[18px] py-[13px] sm:flex-row sm:items-center sm:justify-between">
            <div>
              <div className="text-[13.5px] font-[550]">Start without VPN</div>
              <div className="mt-0.5 text-[12.5px] leading-[1.45] text-fg-3">
                Torrents are held because the VPN was removed. Your real IP address will be visible
                to peers.
              </div>
            </div>
            <Button
              variant="dangerGhost"
              onClick={() => startWithout.mutate()}
              disabled={startWithout.isPending}
            >
              Start without VPN
            </Button>
          </div>
        </Section>
      )}

      {confirmRemove && (
        <Dialog open onOpenChange={(o) => !o && setConfirmRemove(false)}>
          <DialogContent width={460}>
            <DialogHeader
              title="Remove the VPN?"
              description="Every torrent stops and stays held, so your real address is never shown by surprise."
            />
            <DialogBody>
              <p className="m-0 text-fg-2">
                Afterwards, upload another config, or choose “Start without VPN” to run torrents on
                your own connection.
              </p>
            </DialogBody>
            <DialogFooter>
              <span className="flex-1" />
              <DialogClose asChild>
                <Button>Cancel</Button>
              </DialogClose>
              <Button variant="danger" onClick={() => remove.mutate()} disabled={remove.isPending}>
                Remove VPN
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </SettingsPage>
  );
}

function Fact({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="min-w-0">
      <dt className="mb-0.5 text-[11.5px] text-fg-3">{label}</dt>
      <dd className="m-0 truncate font-medium">{children}</dd>
    </div>
  );
}

/**
 * The port the VPN provider forwards, set up on its website (M5): behind
 * the VPN, Umbra listens on it so peers can connect in. Empty is off, and
 * Umbra only connects out. Saving restarts the engine on the new port.
 */
function PortForwarding({ port, onSaved }: { port?: number; onSaved: () => void }) {
  const id = useIds("port");
  const { transfer } = useFeed();
  const [error, setError] = useState<string>();
  const save = useMutation({
    mutationFn: (p: number) => unwrap(api.PUT("/vpn/port-forwarding", { body: { port: p } })),
    onSuccess: (_, p) => {
      setError(undefined);
      toast.success(p ? `Listening on port ${p} through the VPN` : "Port forwarding off");
      onSaved();
    },
    onError: (err) =>
      setError(err instanceof RequestError ? (err.fields.port ?? err.message) : errorText(err)),
  });
  return (
    <Section title="Port forwarding">
      <Row
        label="Forwarded port"
        help="If your VPN provider forwards a port to you, enter it so peers can connect in. Set it up in your VPN account (AirVPN: Client Area → Ports), with the same number as the local port. Empty: Umbra only connects out."
        htmlFor={id.port}
        error={error}
      >
        <NumberBox
          id={id.port}
          value={port ?? 0}
          placeholder="Off"
          onCommit={(v) => save.mutate(Math.round(v))}
          invalid={!!error}
        />
      </Row>
      {port ? (
        <div className="flex items-center gap-2 border-t border-border px-[18px] py-[11px] text-[12.5px] text-fg-2">
          <Dot tone={transfer?.incoming ? "ok" : "none"} />
          {transfer?.incoming
            ? `Peers are connecting in on port ${port}.`
            : `No incoming connections yet on port ${port}. Peers find it through trackers, so this can take a few minutes.`}
        </div>
      ) : null}
    </Section>
  );
}
