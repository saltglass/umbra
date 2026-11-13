import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, FileText, Pencil, RefreshCw, ShieldCheck, Upload } from "lucide-react";
import { useRef, useState } from "react";
import { toast } from "sonner";
import { api, RequestError, unwrap } from "@/api/client";
import type { components } from "@/api/schema";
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
import { Input } from "@/components/ui/input";
import { Notice } from "@/components/ui/notice";
import { Switch } from "@/components/ui/switch";
import { useFeed } from "@/hooks/feed";
import { errorText, vpnQuery } from "@/hooks/torrents";
import { heldWords } from "@/lib/held";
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

type Saved = components["schemas"]["VpnProfile"];

/** "14:02", or "4 Nov, 14:02" on another day. */
function when(iso: string): string {
  const d = new Date(iso);
  const time = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  if (d.toDateString() === new Date().toDateString()) return time;
  return `${d.toLocaleDateString([], { day: "numeric", month: "short" })}, ${time}`;
}

/**
 * Settings → VPN (the design's VPN page): the tunnel's state and the
 * addresses, the saved WireGuard configs (M9; their private keys are
 * stored encrypted and never shown), which one is in use and its forwarded
 * port, switching to the next when it's down, the kill switch (always on),
 * and "Start without VPN" when torrents are held.
 */
export function VpnPage() {
  const qc = useQueryClient();
  const { data: vpn } = useQuery({ ...vpnQuery, refetchInterval: 10_000 });
  const [removing, setRemoving] = useState<Saved>();
  const [editing, setEditing] = useState<Saved>();
  const [uploadError, setUploadError] = useState<string>();
  const fileRef = useRef<HTMLInputElement>(null);
  const refresh = () => qc.invalidateQueries({ queryKey: vpnQuery.queryKey });

  const check = useMutation({
    mutationFn: () => unwrap(api.GET("/vpn", { params: { query: { refresh: true } } })),
    onSuccess: (v) => qc.setQueryData(vpnQuery.queryKey, v),
    onError: (err) => toast.error(errorText(err)),
  });
  const upload = useMutation({
    mutationFn: (config: string) => unwrap(api.POST("/vpn/configs", { body: { config } })),
    onSuccess: (added) => {
      setUploadError(undefined);
      toast.success(
        added.inUse
          ? "VPN config saved; connecting"
          : `Saved ${added.name}. “Use this one” switches to it.`,
      );
      void refresh();
    },
    onError: (err) =>
      setUploadError(
        err instanceof RequestError ? (err.fields.config ?? err.message) : errorText(err),
      ),
  });
  const remove = useMutation({
    mutationFn: (p: Saved) =>
      unwrap(api.DELETE("/vpn/configs/{id}", { params: { path: { id: p.id } } })),
    onSuccess: (_, p) => {
      setRemoving(undefined);
      toast.success(
        saved.length === 1
          ? "VPN removed; torrents are held until you choose what to do"
          : `Removed ${p.name}`,
      );
      void refresh();
    },
    onError: (err) => toast.error(errorText(err)),
  });
  const use = useMutation({
    mutationFn: (p: Saved) =>
      unwrap(api.POST("/vpn/configs/{id}/use", { params: { path: { id: p.id } } })),
    onSuccess: (_, p) => {
      toast.success(`Switching to ${p.name}; connecting`);
      void refresh();
    },
    onError: (err) => toast.error(errorText(err)),
  });
  const order = useMutation({
    mutationFn: (ids: string[]) => unwrap(api.PUT("/vpn/order", { body: { ids } })),
    onSuccess: () => void refresh(),
    onError: (err) => toast.error(errorText(err)),
  });
  const move = (i: number, by: number) => {
    const ids = saved.map((p) => p.id);
    const [moved] = ids.splice(i, 1);
    if (moved) ids.splice(i + by, 0, moved);
    order.mutate(ids);
  };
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
  const look =
    state === "held" ? { ...looks.held, title: heldWords(vpn?.heldReason).title } : looks[state];
  const saved = vpn?.saved ?? [];
  const current = saved.find((p) => p.inUse);
  const switched = vpn?.lastSwitch?.toId === current?.id ? vpn?.lastSwitch : undefined;
  return (
    <SettingsPage
      title="VPN"
      lead="All torrent traffic goes through a WireGuard tunnel. If the tunnel drops, torrents stop. Nothing falls back to your normal connection."
    >
      <Section className="pb-1">
        <div className="flex flex-wrap items-center gap-3 px-[18px] pt-4 pb-1.5">
          <Dot tone={look.tone} className="size-[11px]" />
          <div className="min-w-0 flex-1">
            <div className="text-base font-[650]">
              {vpn ? look.title : "Loading…"}
              {current && state !== "none" && (
                <span className="font-normal text-fg-2"> · {current.name}</span>
              )}
            </div>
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
        {switched && (
          <div className="px-[18px] pb-3">
            <Notice tone="info">
              Switched here from {switched.fromName} at {when(switched.at)}: it was down for{" "}
              {switched.minutes} {switched.minutes === 1 ? "minute" : "minutes"}.
            </Notice>
          </div>
        )}
      </Section>

      <Section
        title="Saved VPNs"
        description="Upload the .conf files from your VPN provider. The private keys are stored encrypted and are never shown again. Switching tries them from the top."
      >
        {saved.map((p, i) => (
          <div
            key={p.id}
            className="flex flex-col gap-2.5 border-t border-border px-[18px] py-[11px] sm:flex-row sm:items-center sm:gap-4"
          >
            <span className="flex min-w-0 flex-1 items-center gap-3">
              <FileText className="size-4 flex-none text-fg-3" aria-hidden="true" />
              <span className="min-w-0">
                <span className="flex items-center gap-2">
                  <span className="truncate text-[13.5px] font-[550]">{p.name}</span>
                  {p.inUse && <Badge tone="ok">In use</Badge>}
                </span>
                <span className="mt-px block truncate text-[12.5px] text-fg-3">
                  {p.problem ? (
                    <span className="text-bad">{p.problem}</span>
                  ) : (
                    [
                      p.endpoint && <span className="font-mono">{p.endpoint}</span>,
                      p.forwardedPort ? `port ${p.forwardedPort} forwarded` : "no forwarded port",
                      p.publicKey && `public key ${p.publicKey}`,
                    ]
                      .filter(Boolean)
                      .map((part, j) => (
                        // biome-ignore lint/suspicious/noArrayIndexKey: a fixed list of parts
                        <span key={j}>
                          {j > 0 && " · "}
                          {part}
                        </span>
                      ))
                  )}
                </span>
              </span>
            </span>
            <span className="flex flex-none flex-wrap items-center gap-1.5">
              {!p.inUse && (
                <Button onClick={() => use.mutate(p)} disabled={use.isPending || !!p.problem}>
                  Use this one
                </Button>
              )}
              {saved.length > 1 && (
                <>
                  <Button
                    variant="ghost"
                    size="icon"
                    aria-label={`Move ${p.name} up`}
                    disabled={i === 0 || order.isPending}
                    onClick={() => move(i, -1)}
                  >
                    <ArrowUp aria-hidden="true" />
                  </Button>
                  <Button
                    variant="ghost"
                    size="icon"
                    aria-label={`Move ${p.name} down`}
                    disabled={i === saved.length - 1 || order.isPending}
                    onClick={() => move(i, 1)}
                  >
                    <ArrowDown aria-hidden="true" />
                  </Button>
                </>
              )}
              <Button
                variant="ghost"
                size="icon"
                aria-label={`Edit ${p.name}`}
                onClick={() => setEditing(p)}
              >
                <Pencil aria-hidden="true" />
              </Button>
              <Button variant="dangerGhost" onClick={() => setRemoving(p)}>
                Remove
              </Button>
            </span>
          </div>
        ))}
        <div className={cn("px-[18px] pb-4", saved.length > 0 && "border-t border-border pt-4")}>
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
              {saved.length
                ? "Drop another .conf here to save it, or "
                : "Drop your .conf here, or "}
              <span className="font-[550] text-accent-text">choose a file</span>
            </span>
          </button>
          <input
            ref={fileRef}
            type="file"
            accept=".conf,text/plain"
            hidden
            onChange={(e) => {
              void readFile(e.target.files?.[0]);
              e.target.value = "";
            }}
          />
          {uploadError && (
            <p role="alert" className="mt-2 mb-0 text-[12.5px] text-bad">
              {uploadError}
            </p>
          )}
        </div>
      </Section>

      {current && (
        <PortForwarding
          key={current.id}
          vpn={current}
          port={vpn?.forwardedPort}
          onSaved={refresh}
        />
      )}

      {vpn?.configured && (
        <Failover
          enabled={vpn.failover.enabled}
          minutes={vpn.failover.minutes}
          others={saved.length > 1}
          onSaved={refresh}
        />
      )}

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

      {/* Not offered where it does nothing (a saved VPN that can't be used). */}
      {state === "held" && heldWords(vpn?.heldReason).startWithout !== null && (
        <Section className={cn("border-dashed bg-transparent")}>
          <div className="flex flex-col gap-3 px-[18px] py-[13px] sm:flex-row sm:items-center sm:justify-between">
            <div>
              <div className="text-[13.5px] font-[550]">Start without VPN</div>
              <div className="mt-0.5 text-[12.5px] leading-[1.45] text-fg-3">
                {heldWords(vpn?.heldReason).startWithout}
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

      {removing && (
        <RemoveDialog
          vpn={removing}
          saved={saved}
          pending={remove.isPending}
          onRemove={() => remove.mutate(removing)}
          onClose={() => setRemoving(undefined)}
        />
      )}
      {editing && (
        <EditDialog
          vpn={editing}
          onClose={() => setEditing(undefined)}
          onSaved={() => {
            setEditing(undefined);
            void refresh();
          }}
        />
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
 * The port the VPN provider forwards to the VPN in use, set up on its
 * website (M5): behind the VPN, Umbra listens on it so peers can connect
 * in. Empty is off, and Umbra only connects out. Each saved VPN keeps its
 * own (M9; the others' are in their Edit dialogs). Saving restarts the
 * engine on the new port.
 */
function PortForwarding({
  vpn,
  port,
  onSaved,
}: {
  vpn: Saved;
  port?: number;
  onSaved: () => void;
}) {
  const id = useIds("port");
  const { transfer } = useFeed();
  const [error, setError] = useState<string>();
  const save = useMutation({
    mutationFn: (p: number) =>
      unwrap(
        api.PATCH("/vpn/configs/{id}", {
          params: { path: { id: vpn.id } },
          body: { forwardedPort: p },
        }),
      ),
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
        help={`If your VPN provider forwards a port to ${vpn.name}, enter it so peers can connect in. Set it up in your VPN account (AirVPN: Client Area → Ports), with the same number as the local port. Empty: Umbra only connects out.`}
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

/**
 * Switching to the next saved VPN when the one in use has been down for a
 * while (M9; off by default). It only ever picks another saved VPN.
 */
function Failover({
  enabled,
  minutes,
  others,
  onSaved,
}: {
  enabled: boolean;
  minutes: number;
  others: boolean;
  onSaved: () => void;
}) {
  const id = useIds("on", "minutes");
  const [error, setError] = useState<string>();
  const save = useMutation({
    mutationFn: (body: { enabled: boolean; minutes: number }) =>
      unwrap(api.PUT("/vpn/failover", { body })),
    onSuccess: () => {
      setError(undefined);
      onSaved();
    },
    onError: (err) =>
      setError(err instanceof RequestError ? (err.fields.minutes ?? err.message) : errorText(err)),
  });
  return (
    <Section title="Switch when down">
      <Row
        label="Switch to the next VPN"
        help={
          others
            ? "If the VPN in use is down for this long, Umbra tries the next one in the list, and keeps going round it until one connects. It never switches back by itself."
            : "Save a second VPN for this to do anything."
        }
        htmlFor={id.on}
      >
        <Switch
          id={id.on}
          checked={enabled}
          onCheckedChange={(on) => save.mutate({ enabled: on, minutes })}
        />
      </Row>
      {enabled && (
        <Row label="Down for" htmlFor={id.minutes} error={error}>
          <NumberBox
            id={id.minutes}
            value={minutes}
            unit="min"
            empty={-1}
            onCommit={(v) => save.mutate({ enabled, minutes: Math.round(v) })}
            invalid={!!error}
          />
        </Row>
      )}
    </Section>
  );
}

function RemoveDialog({
  vpn,
  saved,
  pending,
  onRemove,
  onClose,
}: {
  vpn: Saved;
  saved: Saved[];
  pending: boolean;
  onRemove: () => void;
  onClose: () => void;
}) {
  const last = saved.length === 1;
  const at = saved.findIndex((p) => p.id === vpn.id);
  const next = saved[(at + 1) % saved.length];
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent width={460}>
        <DialogHeader
          title={last ? "Remove the VPN?" : `Remove ${vpn.name}?`}
          description={
            last
              ? "Every torrent stops and stays held, so your real address is never shown by surprise."
              : vpn.inUse
                ? `It's in use: torrents switch to ${next?.name}.`
                : "It isn't in use, so nothing stops."
          }
        />
        {last && (
          <DialogBody>
            <p className="m-0 text-fg-2">
              Afterwards, upload another config, or choose “Start without VPN” to run torrents on
              your own connection.
            </p>
          </DialogBody>
        )}
        <DialogFooter>
          <span className="flex-1" />
          <DialogClose asChild>
            <Button>Cancel</Button>
          </DialogClose>
          <Button variant="danger" onClick={onRemove} disabled={pending}>
            {last ? "Remove VPN" : "Remove"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** A saved VPN's name, forwarded port and file. */
function EditDialog({
  vpn,
  onClose,
  onSaved,
}: {
  vpn: Saved;
  onClose: () => void;
  onSaved: () => void;
}) {
  const id = useIds("name", "port", "file");
  const [name, setName] = useState(vpn.name);
  const [port, setPort] = useState(vpn.forwardedPort ? String(vpn.forwardedPort) : "");
  const [config, setConfig] = useState<{ file: string; text: string }>();
  const [errors, setErrors] = useState<Record<string, string>>({});
  const fileRef = useRef<HTMLInputElement>(null);
  const save = useMutation({
    mutationFn: () =>
      unwrap(
        api.PATCH("/vpn/configs/{id}", {
          params: { path: { id: vpn.id } },
          body: {
            name,
            forwardedPort: port.trim() === "" ? 0 : Number(port),
            ...(config && { config: config.text }),
          },
        }),
      ),
    onSuccess: () => {
      toast.success(`Saved ${name.trim()}`);
      onSaved();
    },
    onError: (err) =>
      err instanceof RequestError && Object.keys(err.fields).length
        ? setErrors(err.fields)
        : toast.error(errorText(err)),
  });
  const portNumber = Number(port);
  const portBad = port.trim() !== "" && !Number.isInteger(portNumber);
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent width={460}>
        <DialogHeader
          title={`Edit ${vpn.name}`}
          description={
            vpn.inUse
              ? "It's in use: a new file or port restarts every torrent for a few seconds."
              : undefined
          }
        />
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (!portBad) save.mutate();
          }}
        >
          <DialogBody className="grid gap-4">
            <Field id={id.name} label="Name" error={errors.name}>
              <Input
                id={id.name}
                value={name}
                maxLength={60}
                onChange={(e) => setName(e.target.value)}
                aria-invalid={!!errors.name}
              />
            </Field>
            <Field
              id={id.port}
              label="Forwarded port"
              help="The port your VPN provider forwards to this config. Empty: none."
              error={portBad ? "A port is a whole number." : errors.port}
            >
              <Input
                id={id.port}
                inputMode="numeric"
                value={port}
                placeholder="Off"
                onChange={(e) => setPort(e.target.value)}
                aria-invalid={portBad || !!errors.port}
                className="w-28 text-right font-mono tabular-nums"
              />
            </Field>
            <Field
              id={id.file}
              label="WireGuard config"
              help={
                config
                  ? `${config.file} replaces the saved file.`
                  : "Keep the saved file, or choose a new one."
              }
              error={errors.config}
            >
              <Button id={id.file} type="button" onClick={() => fileRef.current?.click()}>
                <Upload aria-hidden="true" />
                Choose a .conf file
              </Button>
              <input
                ref={fileRef}
                type="file"
                accept=".conf,text/plain"
                hidden
                data-testid="edit-file"
                onChange={async (e) => {
                  const f = e.target.files?.[0];
                  if (f) setConfig({ file: f.name, text: await f.text() });
                }}
              />
            </Field>
          </DialogBody>
          <DialogFooter>
            <span className="flex-1" />
            <DialogClose asChild>
              <Button type="button">Cancel</Button>
            </DialogClose>
            <Button variant="primary" type="submit" disabled={save.isPending || portBad}>
              Save
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function Field({
  id,
  label,
  help,
  error,
  children,
}: {
  id: string;
  label: string;
  help?: string;
  error?: string;
  children: React.ReactNode;
}) {
  return (
    <div className="grid gap-1.5">
      <label htmlFor={id} className="text-[13px] font-[550]">
        {label}
      </label>
      <div className="flex items-center gap-2">{children}</div>
      {help && <div className="text-[12.5px] text-fg-3">{help}</div>}
      {error && (
        <div role="alert" className="text-[12.5px] text-bad">
          {error}
        </div>
      )}
    </div>
  );
}
