import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { AlertCircle, KeyRound } from "lucide-react";
import { type FormEvent, useState } from "react";
import { api, RequestError, unwrap } from "@/api/client";
import { Logo } from "@/components/Logo";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { authStateQuery } from "@/hooks/auth";
import { urlBase } from "@/lib/utils";
import { platform } from "@/platform";

/** What the provider's answer (?sso=) means, in words, when sign-in failed. */
const ssoProblem: Record<string, string> = {
  off: "Single sign-on is turned off.",
  expired: "That took too long, or was started in another browser. Try again.",
  not_linked:
    "That provider account isn't linked to an Umbra account. Sign in with your password, then link it in Settings → Security.",
  not_in_group: "Your provider account isn't in the group Umbra requires.",
  denied: "The provider refused.",
  failed: "Single sign-on didn't work.",
};

/**
 * Sign in, or, on a brand-new install, create the first account. With
 * single sign-on on, "Sign in with single sign-on" takes the browser to the
 * provider and back; with password sign-in turned off, it is the only way.
 */
export function LoginPage() {
  return platform().signIn ? <SignIn /> : <Restarting />;
}

/**
 * In the desktop app: its session ends only when Umbra stops, and the app
 * then starts Umbra again and signs this window in itself.
 */
function Restarting() {
  return (
    <main className="flex h-full flex-col items-center justify-center gap-4 px-4 text-center">
      <Logo size={36} />
      <p role="status" className="m-0 text-fg-2">
        Umbra is restarting…
      </p>
    </main>
  );
}

function SignIn() {
  const { data: state, isPending } = useQuery(authStateQuery);
  const { redirect, sso: ssoResult, detail } = useSearch({ from: "/login" });
  const navigate = useNavigate();
  const qc = useQueryClient();
  const setup = state?.setupRequired ?? false;
  const ssoOn = !setup && (state?.ssoEnabled ?? false);
  // Without password sign-in the form would only ever fail, unless there's
  // no other way in at all: then it stays, so the page is never empty.
  const showPassword = setup || (state?.localLoginEnabled ?? true) || !ssoOn;
  // Shown even when single sign-on is off now ("off" is one of the answers).
  const ssoMessage = !setup && ssoResult ? (ssoProblem[ssoResult] ?? ssoProblem.failed) : undefined;

  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [mismatch, setMismatch] = useState(false);

  const submit = useMutation({
    mutationFn: () => {
      const body = { username, password };
      return unwrap(setup ? api.POST("/auth/setup", { body }) : api.POST("/auth/login", { body }));
    },
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: ["auth"] });
      // Only paths inside the app; never an address someone put in a link.
      const to = redirect?.startsWith("/") && !redirect.startsWith("//") ? redirect : "/";
      navigate({ to });
    },
  });

  function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (setup && password !== confirm) {
      setMismatch(true);
      return;
    }
    setMismatch(false);
    submit.mutate();
  }

  const err = submit.error instanceof RequestError ? submit.error : undefined;
  const fields = err?.fields ?? {};

  return (
    <main className="flex min-h-full items-center justify-center bg-bg px-4 py-10">
      <div className="w-full max-w-[380px]">
        <div className="mb-6 flex justify-center">
          <Logo size={36} />
        </div>
        <div className="rounded-lg border border-border-2 bg-panel p-6 shadow-pop">
          <h1 className="m-0 text-base font-semibold tracking-[-0.01em]">
            {setup ? "Create your account" : "Sign in"}
          </h1>
          <p className="mt-1 mb-5 text-fg-2">
            {setup
              ? "This is a new Umbra. Choose the username and password you'll sign in with."
              : "Welcome back."}
          </p>

          {isPending ? null : (
            <>
              {ssoMessage && (
                <div
                  role="alert"
                  className="mb-4 flex items-start gap-2 rounded-md bg-bad-bg px-3 py-2.5 text-[12.5px]"
                >
                  <AlertCircle className="mt-px size-4 shrink-0 text-bad" aria-hidden="true" />
                  <span>
                    {ssoMessage}
                    {ssoResult === "failed" && detail ? ` ${detail}` : ""}
                  </span>
                </div>
              )}
              {ssoOn && (
                <Button
                  asChild
                  variant={showPassword ? "default" : "primary"}
                  size="lg"
                  className="w-full"
                >
                  {/* A browser navigation, not an API call: it goes to the provider. */}
                  <a href={`${urlBase()}/api/v1/auth/sso/start`}>
                    <KeyRound className="size-4" aria-hidden="true" />
                    Sign in with single sign-on
                  </a>
                </Button>
              )}
              {ssoOn && showPassword && (
                <p className="my-4 text-center text-xs text-fg-3">or with your password</p>
              )}
              {showPassword && (
                <form onSubmit={onSubmit} className="flex flex-col gap-4" noValidate>
                  <div>
                    <Label htmlFor="username">Username</Label>
                    <Input
                      id="username"
                      autoComplete="username"
                      value={username}
                      onChange={(e) => setUsername(e.target.value)}
                      aria-invalid={!!fields.username}
                      required
                      autoFocus
                    />
                    {fields.username && <FieldError>{fields.username}</FieldError>}
                  </div>
                  <div>
                    <Label htmlFor="password">Password</Label>
                    <Input
                      id="password"
                      type="password"
                      autoComplete={setup ? "new-password" : "current-password"}
                      value={password}
                      onChange={(e) => setPassword(e.target.value)}
                      aria-invalid={!!fields.password}
                      required
                    />
                    {fields.password && <FieldError>{fields.password}</FieldError>}
                    {setup && !fields.password && (
                      <p className="mt-1.5 text-xs text-fg-3">At least 8 characters.</p>
                    )}
                  </div>
                  {setup && (
                    <div>
                      <Label htmlFor="confirm">Password again</Label>
                      <Input
                        id="confirm"
                        type="password"
                        autoComplete="new-password"
                        value={confirm}
                        onChange={(e) => setConfirm(e.target.value)}
                        aria-invalid={mismatch}
                        required
                      />
                      {mismatch && <FieldError>The two passwords don't match.</FieldError>}
                    </div>
                  )}

                  {err && Object.keys(fields).length === 0 && (
                    <div
                      role="alert"
                      className="flex items-start gap-2 rounded-md bg-bad-bg px-3 py-2.5 text-[12.5px]"
                    >
                      <AlertCircle className="mt-px size-4 shrink-0 text-bad" aria-hidden="true" />
                      <span>{err.message}</span>
                    </div>
                  )}

                  <Button type="submit" variant="primary" size="lg" disabled={submit.isPending}>
                    {setup ? "Create account" : "Sign in"}
                  </Button>
                </form>
              )}
            </>
          )}
        </div>
      </div>
    </main>
  );
}

function FieldError({ children }: { children: React.ReactNode }) {
  return <p className="mt-1.5 text-xs text-bad">{children}</p>;
}
