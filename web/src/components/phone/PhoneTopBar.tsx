import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { FileText, Layers, LogOut, Menu, Settings, Turtle } from "lucide-react";
import { useId, useState } from "react";
import { Logo } from "@/components/Logo";
import { VpnPopover } from "@/components/shell/Popovers";
import { VpnIndicator } from "@/components/shell/TopBar";
import { Button } from "@/components/ui/button";
import { Dialog, DialogTrigger, SheetContent } from "@/components/ui/dialog";
import { Switch } from "@/components/ui/switch";
import { authStateQuery, useLogout } from "@/hooks/auth";
import type { Transfer } from "@/hooks/feed";
import { usePreferences } from "@/hooks/preferences";
import { useVersion } from "@/hooks/system";
import { useSlowMode } from "@/hooks/torrents";
import type { Theme } from "@/lib/theme";
import { cn } from "@/lib/utils";
import { platform } from "@/platform";

/**
 * The phone's top bar (umbra.css .ptop): ☰, which opens the menu from the
 * same side (the pages, slow mode, the theme and sign out: what the
 * desktop's top bar and account menu hold), the logo, and the VPN with
 * the IP peers see.
 */
export function PhoneTopBar({ transfer }: { transfer?: Transfer }) {
  const [open, setOpen] = useState(false);
  const version = useVersion();
  return (
    <header className="rule-b flex h-[52px] flex-none items-center gap-1.5 bg-[var(--topbar-bg)] pt-[env(safe-area-inset-top)] pr-3.5 pl-1">
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogTrigger asChild>
          <Button variant="ghost" size="icon" className="size-11" aria-label="Menu">
            <Menu className="!size-5" aria-hidden="true" />
          </Button>
        </DialogTrigger>
        <SheetContent title="Menu">
          <PhoneMenu transfer={transfer} onClose={() => setOpen(false)} />
        </SheetContent>
      </Dialog>
      <Link
        to="/"
        className="text-fg no-underline"
        aria-label={`Umbra${version ? ` ${version}` : ""}: the torrent list`}
      >
        <Logo note={version} />
      </Link>
      <span className="flex-1" />
      <VpnPopover trigger={<VpnIndicator transfer={transfer} compact />} />
    </header>
  );
}

const themes: { id: Theme; label: string }[] = [
  { id: "dark", label: "Dark" },
  { id: "light", label: "Light" },
  { id: "system", label: "System" },
];

function PhoneMenu({ transfer, onClose }: { transfer?: Transfer; onClose: () => void }) {
  const { data: state } = useQuery(authStateQuery);
  const { theme, setTheme } = usePreferences();
  const slow = useSlowMode();
  const logout = useLogout();
  const navigate = useNavigate();
  const slowId = useId();
  const name = state?.user?.username;
  const link =
    "flex h-11 items-center gap-3 rounded-md px-3 font-medium text-fg-2 no-underline [&>svg]:size-[18px]";
  const active = { className: "bg-sel !text-fg [&>svg]:text-accent-text" };
  return (
    <>
      <div className="mb-2 flex items-center px-2 pt-1">
        <Logo />
      </div>
      <nav aria-label="Pages" className="flex flex-col gap-0.5">
        <Link
          to="/"
          className={link}
          activeProps={active}
          activeOptions={{ exact: true }}
          onClick={onClose}
        >
          <Layers aria-hidden="true" />
          Torrents
        </Link>
        <Link to="/settings/downloads" className={link} activeProps={active} onClick={onClose}>
          <Settings aria-hidden="true" />
          Settings
        </Link>
        <Link to="/system/logs" className={link} activeProps={active} onClick={onClose}>
          <FileText aria-hidden="true" />
          Logs
        </Link>
      </nav>
      <div className="my-2 h-px bg-border" />
      <div className="flex h-11 items-center gap-3 px-3">
        <Turtle className="size-[18px] text-fg-2" aria-hidden="true" />
        <label htmlFor={slowId} className="flex-1 font-medium">
          Slow mode
        </label>
        <Switch
          id={slowId}
          checked={transfer?.slowMode ?? false}
          disabled={!slow.ready}
          onCheckedChange={slow.set}
        />
      </div>
      <fieldset className="m-0 border-0 px-3 py-2">
        <legend className="mb-2 p-0 text-[11px] font-semibold tracking-[0.06em] text-fg-3 uppercase">
          Theme
        </legend>
        <div className="flex gap-1 rounded-md border border-border-2 bg-panel-2 p-[3px]">
          {themes.map((t) => (
            <button
              key={t.id}
              type="button"
              aria-pressed={theme === t.id}
              onClick={() => setTheme(t.id)}
              className={cn(
                "h-9 flex-1 cursor-pointer rounded-sm border-0 bg-transparent font-medium text-fg-2",
                theme === t.id && "bg-sel text-fg",
              )}
            >
              {t.label}
            </button>
          ))}
        </div>
      </fieldset>
      {platform().signIn && (
        <>
          <span className="flex-1" />
          <div className="px-3 pb-1 text-xs text-fg-3">
            {name ? (
              <>
                Signed in as <span className="font-semibold text-fg-2">{name}</span>
              </>
            ) : (
              "Signed in without an account"
            )}
          </div>
          <Button
            variant="ghost"
            className="h-11 justify-start gap-3 px-3 [&_svg]:!size-[18px]"
            onClick={() =>
              logout.mutate(undefined, {
                onSuccess: () => navigate({ to: "/login", search: { redirect: undefined } }),
              })
            }
          >
            <LogOut aria-hidden="true" />
            Sign out
          </Button>
        </>
      )}
    </>
  );
}
