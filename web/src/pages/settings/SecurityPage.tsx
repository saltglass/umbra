import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { Copy, KeyRound, Link2, Unlink } from "lucide-react";
import { useEffect, useState } from "react";
import { toast } from "sonner";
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
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogFooter,
  DialogHeader,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/misc";
import { Notice } from "@/components/ui/notice";
import { Switch } from "@/components/ui/switch";
import { authStateQuery } from "@/hooks/auth";
import { errorText } from "@/hooks/torrents";
import { urlBase } from "@/lib/utils";

type Security = components["schemas"]["SecuritySettings"];
type Sso = components["schemas"]["SsoSettings"];

export type SecuritySearch = { sso?: string; detail?: string };

/** What a single sign-on outcome (?sso=) means, in words. */
const ssoOutcome: Record<string, { tone: "info" | "warn" | "bad"; text: string }> = {
  linked: {
    tone: "info",
    text: "Single sign-on is linked: you can now sign in through your provider.",
  },
  off: { tone: "warn", text: "Single sign-on is off. Turn it on below first." },
  expired: {
    tone: "warn",
    text: "That took too long, or was started in another browser. Try again.",
  },
  not_in_group: {
    tone: "bad",
    text: "Your provider account isn't in the required group, so it can't be linked.",
  },
  denied: { tone: "bad", text: "The provider refused." },
  failed: { tone: "bad", text: "Single sign-on didn't work." },
};

const copy = async (text: string, what: string) => {
  try {
    await navigator.clipboard.writeText(text);
    toast.success(`${what} copied`);
  } catch {
    toast.error("The browser didn't allow copying.");
  }
};

/** Settings → Security: password, sign-in, single sign-on, API key, app password, saving files, bypass list, proxies. */
export function SecurityPage() {
  const id = useIds(
    "current",
    "next",
    "again",
    "local",
    "days",
    "bypass",
    "proxies",
    "apikey",
    "apppassword",
    "filedownloads",
  );
  const search = useSearch({ strict: false }) as SecuritySearch;
  const navigate = useNavigate();
  const { data: auth } = useQuery(authStateQuery);
  const g = useSettingsGroup<Security>(
    ["settings", "security"],
    () => unwrap(api.GET("/settings/security")),
    (v) =>
      unwrap(
        api.PUT("/settings/security", {
          body: {
            localLoginEnabled: v.localLoginEnabled,
            bypassNetworks: v.bypassNetworks,
            trustedProxies: v.trustedProxies,
            sessionDays: v.sessionDays,
            fileDownloads: v.fileDownloads,
          },
        }),
      ),
  );
  const s = g.data;
  const outcome = search.sso ? ssoOutcome[search.sso] : undefined;
  const user = auth?.user;

  return (
    <SettingsPage title="Security" lead="Who may use Umbra, and how they sign in.">
      {outcome && (
        <div className="mb-4">
          <Notice tone={outcome.tone}>
            <span className="flex-1">
              {outcome.text} {search.detail}
            </span>
            <Button
              className="flex-none"
              onClick={() => navigate({ to: "/settings/security", search: {} })}
            >
              OK
            </Button>
          </Notice>
        </div>
      )}

      {user?.hasPassword ? (
        <PasswordSection ids={id} />
      ) : !user ? (
        <Section title="Password">
          <p className="m-0 px-[18px] pb-3.5 text-[12.5px] text-fg-2">
            You're in without an account (the bypass list or the API key), so there's no password to
            change here.
          </p>
        </Section>
      ) : null}

      <Section title="Signing in">
        <Row
          label="Password sign-in"
          help={
            <>
              Signing in with a username and password. It can only be turned off while single
              sign-on is on and linked to your account;{" "}
              <code className="font-mono">umbra reset-auth</code> turns it back on.
            </>
          }
          htmlFor={id.local}
          error={g.errors.localLoginEnabled}
        >
          <Switch
            id={id.local}
            checked={s?.localLoginEnabled ?? true}
            disabled={!s}
            onCheckedChange={(on) => g.save({ localLoginEnabled: on })}
          />
        </Row>
        <Row
          label="Stay signed in for"
          help="After this, the browser asks to sign in again."
          htmlFor={id.days}
          error={g.errors.sessionDays}
        >
          <NumberBox
            id={id.days}
            value={s?.sessionDays}
            unit="days"
            onCommit={(v) => g.save({ sessionDays: Math.round(v) })}
            invalid={!!g.errors.sessionDays}
          />
        </Row>
      </Section>

      <SsoSection linkedUser={!!user?.ssoLinked} hasUser={!!user} />

      <Section
        title="API key"
        description="For apps that call Umbra's API, sent as the X-Api-Key header."
      >
        <SecretRow id={id.apikey} kind="apiKey" value={s?.apiKey} />
      </Section>

      <Section
        title="Apps that speak qBittorrent"
        description="For Radarr, Sonarr, Prowlarr, autobrr, cross-seed and dashboards: choose qBittorrent in the app, enter Umbra's address, any username, and this password. It works only for them: it doesn't open the web UI or the API key's API."
      >
        <SecretRow id={id.apppassword} kind="appPassword" value={s?.appPassword} />
      </Section>

      <Section title="Files">
        <Row
          label="Save files to a computer"
          help="Finished files can be saved from this page to the computer or phone you're using: one at a time from the Files tab, or a whole torrent (a zip, for one of several files). Only for someone signed in; never for the apps above."
          htmlFor={id.filedownloads}
        >
          <Switch
            id={id.filedownloads}
            checked={s?.fileDownloads ?? true}
            disabled={!s}
            onCheckedChange={(on) => g.save({ fileDownloads: on })}
          />
        </Row>
      </Section>

      <Section
        title="Networks"
        description="Addresses (192.168.1.5) or networks (192.168.1.0/24), one per line."
      >
        <Row
          label="No sign-in needed from"
          help="Anyone on these addresses uses Umbra without signing in. Behind a reverse proxy every request comes from the proxy: never list the proxy, or a whole server network, here."
          htmlFor={id.bypass}
          error={g.errors.bypassNetworks}
          wide
        >
          <LinesBox
            id={id.bypass}
            value={s?.bypassNetworks ?? []}
            onCommit={(v) => g.save({ bypassNetworks: v })}
            invalid={!!g.errors.bypassNetworks}
          />
        </Row>
        <Row
          label="Trusted reverse proxies"
          help="Only these may tell Umbra the visitor's real address (X-Forwarded-For). Anyone else could pretend to be on the list above."
          htmlFor={id.proxies}
          error={g.errors.trustedProxies}
          wide
        >
          <LinesBox
            id={id.proxies}
            value={s?.trustedProxies ?? []}
            onCommit={(v) => g.save({ trustedProxies: v })}
            invalid={!!g.errors.trustedProxies}
          />
        </Row>
      </Section>
      <SaveStatus status={g.status} error={g.errors[""]} />
    </SettingsPage>
  );
}

function PasswordSection({ ids }: { ids: Record<"current" | "next" | "again", string> }) {
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [again, setAgain] = useState("");
  const [errors, setErrors] = useState<Record<string, string>>({});
  const change = useMutation({
    mutationFn: () =>
      unwrap(api.POST("/auth/password", { body: { currentPassword: current, newPassword: next } })),
    onSuccess: () => {
      toast.success("Password changed; other browsers are signed out");
      setCurrent("");
      setNext("");
      setAgain("");
      setErrors({});
    },
    onError: (err) =>
      setErrors(
        err instanceof RequestError
          ? { ...err.fields, "": Object.keys(err.fields).length ? "" : err.message }
          : { "": errorText(err) },
      ),
  });
  return (
    <Section title="Password" description="Changing it signs out every other browser.">
      <form
        className="grid grid-cols-1 gap-3 border-t border-border px-[18px] py-[13px] sm:grid-cols-3"
        onSubmit={(e) => {
          e.preventDefault();
          if (next !== again) {
            setErrors({ again: "The two new passwords don't match." });
            return;
          }
          change.mutate();
        }}
      >
        {(
          [
            [
              "current",
              "Current password",
              current,
              setCurrent,
              "current-password",
              errors.currentPassword,
            ],
            ["next", "New password", next, setNext, "new-password", errors.newPassword],
            ["again", "New password again", again, setAgain, "new-password", errors.again],
          ] as const
        ).map(([k, label, value, set, auto, err]) => (
          <div key={k}>
            <label htmlFor={ids[k]} className="mb-1.5 block text-xs font-semibold text-fg-2">
              {label}
            </label>
            <Input
              id={ids[k]}
              type="password"
              autoComplete={auto}
              value={value}
              onChange={(e) => set(e.target.value)}
              aria-invalid={!!err}
            />
            {err && (
              <p role="alert" className="mt-1 mb-0 text-xs text-bad">
                {err}
              </p>
            )}
          </div>
        ))}
        <div className="flex items-center gap-3 sm:col-span-3">
          <Button type="submit" variant="primary" disabled={!current || !next || change.isPending}>
            Change password
          </Button>
          {errors[""] && (
            <span role="alert" className="text-xs text-bad">
              {errors[""]}
            </span>
          )}
        </div>
      </form>
    </Section>
  );
}

function SsoSection({ linkedUser, hasUser }: { linkedUser: boolean; hasUser: boolean }) {
  const id = useIds("on", "issuer", "client", "secret", "group", "redirect");
  const qc = useQueryClient();
  const { data: sso } = useQuery({
    queryKey: ["settings", "sso"],
    queryFn: () => unwrap(api.GET("/settings/sso")),
  });
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [secret, setSecret] = useState("");
  const save = useMutation({
    mutationFn: (change: Partial<Sso> & { clientSecret?: string }) => {
      if (!sso) throw new Error("not loaded");
      const next = { ...sso, ...change };
      return unwrap(
        api.PUT("/settings/sso", {
          body: {
            enabled: next.enabled,
            issuer: next.issuer,
            clientId: next.clientId,
            requiredGroup: next.requiredGroup,
            ...(change.clientSecret !== undefined ? { clientSecret: change.clientSecret } : {}),
          },
        }),
      );
    },
    onSuccess: (saved) => {
      qc.setQueryData(["settings", "sso"], saved);
      setSecret(""); // stored now, never shown again
      void qc.invalidateQueries({ queryKey: authStateQuery.queryKey });
      setErrors({});
    },
    onError: (err) => setErrors(err instanceof RequestError ? err.fields : { "": errorText(err) }),
  });
  const unlink = useMutation({
    mutationFn: () => unwrap(api.DELETE("/auth/sso/link")),
    onSuccess: () => {
      toast.success("Single sign-on unlinked");
      void qc.invalidateQueries({ queryKey: ["settings", "sso"] });
      void qc.invalidateQueries({ queryKey: authStateQuery.queryKey });
    },
    onError: (err) => toast.error(errorText(err)),
  });
  const linked = sso?.linked ?? linkedUser;
  return (
    <Section
      title="Single sign-on"
      description="Sign in through your identity provider (such as Authentik) with OpenID Connect. Linked once to your account, it signs you in; anyone else's provider account is refused."
    >
      <Row label="Use single sign-on" htmlFor={id.on} error={errors.enabled}>
        <Switch
          id={id.on}
          checked={sso?.enabled ?? false}
          disabled={!sso}
          onCheckedChange={(on) => save.mutate({ enabled: on })}
        />
      </Row>
      <Row
        label="Issuer"
        help="The provider's issuer address, exactly. Authentik's ends in a slash: https://auth.example.com/application/o/umbra/"
        htmlFor={id.issuer}
        error={errors.issuer}
        wide
      >
        <TextBox
          id={id.issuer}
          value={sso?.issuer ?? ""}
          mono
          onCommit={(v) => save.mutate({ issuer: v })}
          invalid={!!errors.issuer}
        />
      </Row>
      <Row label="Client ID" htmlFor={id.client} error={errors.clientId}>
        <TextBox
          id={id.client}
          value={sso?.clientId ?? ""}
          mono
          onCommit={(v) => save.mutate({ clientId: v })}
          invalid={!!errors.clientId}
          className="w-64"
        />
      </Row>
      <Row
        label="Client secret"
        help={
          sso?.clientSecretSet
            ? "Stored, encrypted. Type a new one to replace it."
            : "Leave empty for a public client."
        }
        htmlFor={id.secret}
      >
        <Input
          id={id.secret}
          type="password"
          autoComplete="off"
          value={secret}
          placeholder={sso?.clientSecretSet ? "••••••••" : ""}
          onChange={(e) => setSecret(e.target.value)}
          onBlur={() => secret && save.mutate({ clientSecret: secret })}
          className="w-64"
        />
        {sso?.clientSecretSet && (
          <Button variant="ghost" onClick={() => save.mutate({ clientSecret: "" })}>
            Remove
          </Button>
        )}
      </Row>
      <Row
        label="Required group"
        help="Optional. Only people in this provider group may sign in."
        htmlFor={id.group}
        error={errors.requiredGroup}
      >
        <TextBox
          id={id.group}
          value={sso?.requiredGroup ?? ""}
          onCommit={(v) => save.mutate({ requiredGroup: v })}
          className="w-64"
        />
      </Row>
      <Row
        label="Redirect address"
        help="Give this to the provider, as the application's redirect URI."
        htmlFor={id.redirect}
        wide
      >
        <Input
          id={id.redirect}
          readOnly
          value={sso?.redirectUri ?? ""}
          className="font-mono text-xs"
        />
        <Button
          variant="ghost"
          size="icon"
          aria-label="Copy the redirect address"
          onClick={() => sso?.redirectUri && void copy(sso.redirectUri, "Redirect address")}
        >
          <Copy aria-hidden="true" />
        </Button>
      </Row>
      <Row
        label={linked ? "Linked to your account" : "Not linked yet"}
        help={
          linked
            ? "Your provider account signs you in."
            : "Link it once, while signed in with your password: you'll go to the provider and back."
        }
      >
        {linked ? (
          <Button onClick={() => unlink.mutate()} disabled={unlink.isPending}>
            <Unlink aria-hidden="true" />
            Unlink
          </Button>
        ) : (
          <Button
            variant="primary"
            disabled={!sso?.enabled || !hasUser}
            title={!hasUser ? "Sign in with your account first" : undefined}
            onClick={() => window.location.assign(`${urlBase()}/api/v1/auth/sso/start?link=true`)}
          >
            <Link2 aria-hidden="true" />
            Link single sign-on
          </Button>
        )}
      </Row>
      {errors[""] && (
        <p role="alert" className="m-0 px-[18px] pb-3 text-[12.5px] text-bad">
          {errors[""]}
        </p>
      )}
    </Section>
  );
}

/** The words for each secret Umbra makes, and where a new one is made. */
const secrets = {
  apiKey: {
    path: "/settings/security/api-key",
    label: "Key",
    copyLabel: "Copy the API key",
    copied: "API key",
    remake: "Make a new key",
    question: "Make a new API key?",
    warning: "Apps using the old key stop working until they're given the new one.",
    made: "New API key made; give it to your apps",
  },
  appPassword: {
    path: "/settings/security/app-password",
    label: "App password",
    copyLabel: "Copy the app password",
    copied: "App password",
    remake: "Make a new password",
    question: "Make a new app password?",
    warning: "Apps using the old password stop working until they're given the new one.",
    made: "New app password made; give it to your apps",
  },
} as const;

/** A secret Umbra made (the API key, the app password): shown, copied, replaced. */
function SecretRow({
  id,
  kind,
  value,
}: {
  id: string;
  kind: keyof typeof secrets;
  value?: string;
}) {
  const w = secrets[kind];
  const qc = useQueryClient();
  const [confirm, setConfirm] = useState(false);
  const regen = useMutation({
    mutationFn: () => unwrap(api.POST(w.path)),
    onSuccess: () => {
      setConfirm(false);
      toast.success(w.made);
      void qc.invalidateQueries({ queryKey: ["settings", "security"] });
    },
    onError: (err) => toast.error(errorText(err)),
  });
  return (
    <Row label={w.label} htmlFor={id} wide>
      <Input id={id} readOnly value={value ?? ""} className="font-mono text-xs" />
      <Button
        variant="ghost"
        size="icon"
        aria-label={w.copyLabel}
        onClick={() => value && void copy(value, w.copied)}
      >
        <Copy aria-hidden="true" />
      </Button>
      <Button onClick={() => setConfirm(true)}>
        <KeyRound aria-hidden="true" />
        {w.remake}
      </Button>
      {confirm && (
        <Dialog open onOpenChange={(o) => !o && setConfirm(false)}>
          <DialogContent width={440}>
            <DialogHeader title={w.question} description={w.warning} />
            <DialogFooter>
              <span className="flex-1" />
              <DialogClose asChild>
                <Button>Cancel</Button>
              </DialogClose>
              <Button variant="primary" onClick={() => regen.mutate()} disabled={regen.isPending}>
                {w.remake}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </Row>
  );
}

/** A list, one entry per line, saved when the box is left. */
function LinesBox({
  id,
  value,
  onCommit,
  invalid,
}: {
  id: string;
  value: string[];
  onCommit: (v: string[]) => void;
  invalid?: boolean;
}) {
  const [text, setText] = useState(value.join("\n"));
  useEffect(() => setText(value.join("\n")), [value]);
  return (
    <Textarea
      id={id}
      rows={3}
      value={text}
      onChange={(e) => setText(e.target.value)}
      onBlur={() => {
        const lines = text
          .split("\n")
          .map((l) => l.trim())
          .filter(Boolean);
        if (lines.join("\n") !== value.join("\n")) onCommit(lines);
      }}
      aria-invalid={invalid}
      aria-describedby={invalid ? `${id}-error` : undefined}
      className="font-mono text-xs"
      spellCheck={false}
    />
  );
}
