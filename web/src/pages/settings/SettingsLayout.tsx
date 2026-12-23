import { Link, Outlet, useNavigate } from "@tanstack/react-router";
import {
  Archive,
  ArrowDown,
  ArrowLeft,
  Bell,
  FileText,
  Gauge,
  ListOrdered,
  Lock,
  type LucideIcon,
  Palette,
  Plug,
  Shield,
  Sprout,
} from "lucide-react";
import { useRef } from "react";
import { PhoneTopBar } from "@/components/phone/PhoneTopBar";
import { Banners } from "@/components/shell/Banners";
import { TopBar } from "@/components/shell/TopBar";
import { Dot } from "@/components/ui/badge";
import { useFeed } from "@/hooks/feed";
import { useIsPhone } from "@/hooks/phone";
import { usePreferences } from "@/hooks/preferences";
import { platform } from "@/platform";

/**
 * Settings and System → Logs (the design's Settings artboard): the top bar,
 * the pages' menu on the left (umbra.css .snav), the page on the right.
 */
const allPages: { to: string; label: string; icon: LucideIcon }[] = [
  { to: "/settings/downloads", label: "Downloads", icon: ArrowDown },
  { to: "/settings/speed", label: "Speed", icon: Gauge },
  { to: "/settings/queue", label: "Queue", icon: ListOrdered },
  { to: "/settings/seeding", label: "Seeding", icon: Sprout },
  { to: "/settings/connection", label: "Connection", icon: Plug },
  { to: "/settings/vpn", label: "VPN", icon: Shield },
  { to: "/settings/notifications", label: "Notifications", icon: Bell },
  { to: "/settings/security", label: "Security", icon: Lock },
  { to: "/settings/appearance", label: "Appearance", icon: Palette },
];

const vpnDot = {
  connected: "ok",
  connecting: "warn",
  down: "bad",
  held: "bad",
  none: "none",
} as const;

export function SettingsLayout() {
  usePreferences(); // keeps the theme applied
  const { transfer } = useFeed();
  const navigate = useNavigate();
  const searchRef = useRef<HTMLInputElement>(null);
  const phone = useIsPhone();
  const pages = allPages.filter((p) => p.to !== "/settings/security" || platform().signIn);
  return (
    <div className="flex h-full flex-col">
      {phone ? (
        <PhoneTopBar transfer={transfer} />
      ) : (
        <TopBar
          query=""
          onQuery={(q) => navigate({ to: "/", search: { q: q || undefined } })}
          searchRef={searchRef}
          transfer={transfer}
        />
      )}
      <Banners
        transfer={transfer}
        onFreeUpSpace={() =>
          navigate({ to: "/", search: { filter: "seeding", sort: "size", desc: true } })
        }
      />
      <div className="flex min-h-0 flex-1 flex-col md:flex-row">
        <nav
          aria-label="Settings"
          className="flex flex-none gap-0.5 overflow-x-auto border-b border-border bg-[var(--sidebar-bg)] px-2 py-2 md:w-[224px] md:flex-col md:border-r md:border-b-0 md:py-3.5"
        >
          {/* The way back: the logo also goes there, but isn't obviously a link. */}
          <NavLink to="/" icon={ArrowLeft} label="Back to torrents" />
          <div className="mx-2.5 my-2 hidden h-px bg-border md:block" />
          <h2 className="section-title m-0 hidden px-2.5 pt-0.5 pb-[5px] md:block">Settings</h2>
          {pages.map((p) => (
            <NavLink key={p.to} to={p.to} icon={p.icon} label={p.label}>
              {p.to === "/settings/vpn" && transfer && (
                <Dot tone={vpnDot[transfer.vpn]} className="ml-auto" />
              )}
            </NavLink>
          ))}
          <h2 className="section-title m-0 hidden px-2.5 pt-3 pb-[5px] md:block">System</h2>
          <NavLink to="/system/logs" icon={FileText} label="Logs" />
          <NavLink to="/system/backup" icon={Archive} label="Backup" />
        </nav>
        <Outlet />
      </div>
    </div>
  );
}

function NavLink({
  to,
  icon: Icon,
  label,
  children,
}: {
  to: string;
  icon: LucideIcon;
  label: string;
  children?: React.ReactNode;
}) {
  return (
    <Link
      to={to}
      activeOptions={{ exact: true }}
      className="flex h-[30px] flex-none items-center gap-[9px] rounded-sm px-2.5 font-medium whitespace-nowrap text-fg-2 no-underline hover:bg-hover hover:text-fg"
      activeProps={{
        // As the torrent list's sidebar marks its chosen filter (tokens.css → --nav-*).
        className:
          "bg-[var(--nav-active-bg)] font-semibold !text-[var(--nav-active-fg)] shadow-[inset_2px_0_0_var(--nav-active-edge)] [&>svg]:text-accent-text",
        "aria-current": "page",
      }}
    >
      <Icon className="size-4 flex-none" aria-hidden="true" />
      {label}
      {children}
    </Link>
  );
}
