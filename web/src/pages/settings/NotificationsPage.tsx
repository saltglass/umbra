import { useMutation } from "@tanstack/react-query";
import { Send } from "lucide-react";
import { useState } from "react";
import { api, RequestError, unwrap } from "@/api/client";
import type { components } from "@/api/schema";
import {
  NumberBox,
  Row,
  SaveStatus,
  Section,
  SettingsPage,
  TextBox,
  useIds,
  useSettingsGroup,
} from "@/components/settings/parts";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { errorText } from "@/hooks/torrents";
import { cn } from "@/lib/utils";

type Notifications = components["schemas"]["NotificationsSettings"];
/** What's saved: the settings, and a new password when one is typed. */
type Saved = Notifications & { password?: string };
type Security = Notifications["security"];

const securities: { value: Security; label: string; port: number }[] = [
  { value: "starttls", label: "STARTTLS (port 587)", port: 587 },
  { value: "tls", label: "TLS (port 465)", port: 465 },
  { value: "none", label: "None (a relay with no password)", port: 25 },
];

/** The kinds of email, in the order they're listed. */
const events: {
  key: "onFinished" | "onError" | "onVpn" | "onLowDisk";
  label: string;
  help: string;
}[] = [
  {
    key: "onFinished",
    label: "A download finishes",
    help: "Several finishing together come in one email. Torrents whose files were already on disk don't count.",
  },
  {
    key: "onError",
    label: "A torrent has a problem",
    help: "An error, or its files gone missing; also every torrent stopped, by another program on the peer port, say.",
  },
  {
    key: "onVpn",
    label: "The VPN is down",
    help: "Once it has been down for 5 minutes, and again when it's back.",
  },
  {
    key: "onLowDisk",
    label: "The disk is nearly full",
    help: "Below the level Settings → Downloads keeps free, when new downloads start to wait.",
  },
];

/**
 * Settings → Notifications (M6): email when something happens that someone
 * should hear about, sent through a mail service they already have. Not
 * drawn in the design; built in the style of the other pages. Email only
 * (Dan, 2026-11-01).
 */
export function NotificationsPage() {
  const id = useIds("on", "host", "port", "security", "user", "password", "from", "to", "test");
  const g = useSettingsGroup<Saved>(
    ["settings", "notifications"],
    () => unwrap(api.GET("/settings/notifications")),
    (v) => unwrap(api.PUT("/settings/notifications", { body: v })),
  );
  const n = g.data;
  const [password, setPassword] = useState("");
  const [tested, setTested] = useState<{ ok: boolean; text: string }>();
  const test = useMutation({
    mutationFn: async () => {
      await g.settled(); // what was just typed is saved first
      const now = g.latest();
      if (!now) throw new Error("The settings haven't loaded yet.");
      const { passwordSet: _, ...body } = now;
      await unwrap(api.POST("/settings/notifications/test", { body }));
      return now.to;
    },
    onMutate: () => setTested(undefined),
    onSuccess: (to) =>
      setTested({ ok: true, text: `Sent to ${to}. If it doesn't arrive, look in spam.` }),
    onError: (err) =>
      setTested({
        ok: false,
        text:
          err instanceof RequestError && Object.keys(err.fields).length
            ? "Some fields above need attention."
            : errorText(err),
      }),
  });
  const savePassword = (v: string) => {
    g.save({ password: v });
    setPassword(""); // stored now, never shown again
  };
  return (
    <SettingsPage
      title="Notifications"
      lead="Email when something happens you'd want to know about, sent through a mail service you already have. Umbra runs no mail server of its own."
    >
      <Section title="Email">
        <Row
          label="Send emails"
          help="Fill in the mail server first, then turn this on."
          htmlFor={id.on}
          error={g.errors.enabled}
        >
          <Switch
            id={id.on}
            checked={n?.enabled ?? false}
            disabled={!n}
            onCheckedChange={(on) => g.save({ enabled: on })}
          />
        </Row>
      </Section>
      <Section
        title="Mail server"
        description="Your email provider's SMTP settings; its help pages list them. Many providers want an app password here, not your usual one."
      >
        <Row label="Server" htmlFor={id.host} error={g.errors.host}>
          <TextBox
            id={id.host}
            value={n?.host ?? ""}
            placeholder="smtp.example.com"
            onCommit={(v) => g.save({ host: v })}
            invalid={!!g.errors.host}
            className="w-64"
          />
        </Row>
        <Row label="Security" htmlFor={id.security} error={g.errors.security}>
          <Select
            value={n?.security ?? "starttls"}
            disabled={!n}
            onValueChange={(v) => {
              const s = securities.find((x) => x.value === v);
              // The port goes with it, unless someone chose another one.
              const usual = securities.some((x) => x.port === n?.port);
              if (s) g.save({ security: s.value, ...(usual ? { port: s.port } : {}) });
            }}
          >
            <SelectTrigger id={id.security} className="w-64">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {securities.map((s) => (
                <SelectItem key={s.value} value={s.value}>
                  {s.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Row>
        <Row label="Port" htmlFor={id.port} error={g.errors.port}>
          <NumberBox
            id={id.port}
            value={n?.port}
            onCommit={(v) => g.save({ port: Math.round(v) })}
            invalid={!!g.errors.port}
          />
        </Row>
        <Row
          label="Username"
          help="Usually your email address. Leave empty for a relay that takes no password."
          htmlFor={id.user}
          error={g.errors.username}
        >
          <TextBox
            id={id.user}
            value={n?.username ?? ""}
            onCommit={(v) => g.save({ username: v })}
            className="w-64"
          />
        </Row>
        <Row
          label="Password"
          help={
            n?.passwordSet
              ? "Stored, encrypted. Type a new one to replace it."
              : "Sent only over an encrypted connection."
          }
          htmlFor={id.password}
        >
          <Input
            id={id.password}
            type="password"
            autoComplete="off"
            value={password}
            placeholder={n?.passwordSet ? "••••••••" : ""}
            onChange={(e) => setPassword(e.target.value)}
            onBlur={() => password && savePassword(password)}
            onKeyDown={(e) => e.key === "Enter" && password && savePassword(password)}
            className="w-64"
          />
          {n?.passwordSet && (
            <Button variant="ghost" onClick={() => savePassword("")}>
              Remove
            </Button>
          )}
        </Row>
        <Row
          label="From"
          help="The address the emails come from. Your provider may insist it's your own."
          htmlFor={id.from}
          error={g.errors.from}
        >
          <TextBox
            id={id.from}
            value={n?.from ?? ""}
            placeholder="umbra@example.com"
            onCommit={(v) => g.save({ from: v })}
            invalid={!!g.errors.from}
            className="w-64"
          />
        </Row>
        <Row
          label="To"
          help="Where they go. Several addresses are separated by commas."
          htmlFor={id.to}
          error={g.errors.to}
        >
          <TextBox
            id={id.to}
            value={n?.to ?? ""}
            placeholder="you@example.com"
            onCommit={(v) => g.save({ to: v })}
            invalid={!!g.errors.to}
            className="w-64"
          />
        </Row>
        <Row
          label="Send a test email"
          help={
            tested ? (
              <span role="status" className={cn(tested.ok ? "text-ok" : "text-bad")}>
                {tested.text}
              </span>
            ) : (
              "Checks the settings above with your mail server, now."
            )
          }
          htmlFor={id.test}
        >
          <Button
            id={id.test}
            disabled={!n?.host || !n?.from || !n?.to || test.isPending}
            onClick={() => test.mutate()}
          >
            <Send aria-hidden="true" />
            {test.isPending ? "Sending…" : "Send"}
          </Button>
        </Row>
      </Section>
      <Section title="Email me when">
        {events.map((e) => (
          <Row key={e.key} label={e.label} help={e.help} htmlFor={`${id.on}-${e.key}`}>
            <Switch
              id={`${id.on}-${e.key}`}
              checked={n?.[e.key] ?? false}
              disabled={!n}
              onCheckedChange={(on) => g.save({ [e.key]: on })}
            />
          </Row>
        ))}
      </Section>
      <SaveStatus status={g.status} error={g.errors[""]} />
    </SettingsPage>
  );
}
