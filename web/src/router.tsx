import type { QueryClient } from "@tanstack/react-query";
import {
  createRootRouteWithContext,
  createRoute,
  createRouter,
  Link,
  lazyRouteComponent,
  Outlet,
  type RouterHistory,
  redirect,
} from "@tanstack/react-router";
import { FirstLaunchGate } from "@/components/shell/FirstLaunch";
import { Toaster } from "@/components/ui/toaster";
import { authStateQuery } from "@/hooks/auth";
import { vpnQuery } from "@/hooks/torrents";
import { urlBase } from "@/lib/utils";
import { BackupPage } from "@/pages/BackupPage";
import { LoginPage } from "@/pages/LoginPage";
import { LogsPage } from "@/pages/LogsPage";
import { AppearancePage } from "@/pages/settings/AppearancePage";
import { ConnectionPage, DownloadsPage, QueuePage } from "@/pages/settings/BasicPages";
import { NotificationsPage } from "@/pages/settings/NotificationsPage";
import { SecurityPage, type SecuritySearch } from "@/pages/settings/SecurityPage";
import { SeedingPage } from "@/pages/settings/SeedingPage";
import { SettingsLayout } from "@/pages/settings/SettingsLayout";
import { SpeedPage } from "@/pages/settings/SpeedPage";
import { VpnPage } from "@/pages/settings/VpnPage";
import { TorrentsPage, validateTorrentsSearch } from "@/pages/TorrentsPage";
import { choosePlatform, platform } from "@/platform";

type Context = { queryClient: QueryClient };

const rootRoute = createRootRouteWithContext<Context>()({
  component: () => (
    <>
      <Outlet />
      <Toaster />
    </>
  ),
  notFoundComponent: NotFound,
});

const loginRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/login",
  validateSearch: (
    s: Record<string, unknown>,
  ): { redirect?: string; sso?: string; detail?: string } => ({
    redirect: typeof s.redirect === "string" ? s.redirect : undefined,
    // Where single sign-on sends the browser back with a problem.
    sso: typeof s.sso === "string" ? s.sso : undefined,
    detail: typeof s.detail === "string" ? s.detail : undefined,
  }),
  component: LoginPage,
});

// Everything else requires being signed in (or on the bypass list).
const appRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: "app",
  beforeLoad: async ({ context, location }) => {
    const state = await context.queryClient.ensureQueryData(authStateQuery);
    if (!state.authenticated) {
      throw redirect({ to: "/login", search: { redirect: location.href } });
    }
    choosePlatform(state);
    if (platform().firstLaunch) {
      // So the first launch's question doesn't flash up after the page. If it
      // can't be fetched, the page opens anyway and its feed decides.
      await context.queryClient.ensureQueryData(vpnQuery).catch(() => undefined);
    }
  },
  component: () => (
    <FirstLaunchGate>
      <Outlet />
    </FirstLaunchGate>
  ),
});

const indexRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/",
  validateSearch: validateTorrentsSearch,
  component: TorrentsPage,
});

// Settings and System → Logs, in their own layout (a menu of pages).
const settingsLayout = createRoute({
  getParentRoute: () => appRoute,
  id: "settingsPages",
  component: SettingsLayout,
});
// Generic, so each route keeps its path's exact text (typed links).
const page = <P extends string>(path: P, component: () => React.ReactNode) =>
  createRoute({ getParentRoute: () => settingsLayout, path, component });
const settingsIndex = createRoute({
  getParentRoute: () => appRoute,
  path: "/settings",
  beforeLoad: () => {
    throw redirect({ to: "/settings/downloads" });
  },
});
const securityRoute = createRoute({
  getParentRoute: () => settingsLayout,
  path: "/settings/security",
  validateSearch: (s: Record<string, unknown>): SecuritySearch => ({
    sso: typeof s.sso === "string" ? s.sso : undefined,
    detail: typeof s.detail === "string" ? s.detail : undefined,
  }),
  beforeLoad: () => {
    if (!platform().signIn) throw redirect({ to: "/settings/downloads" });
  },
  component: SecurityPage,
});
const settingsRoutes = [
  settingsIndex,
  settingsLayout.addChildren([
    page("/settings/downloads", DownloadsPage),
    page("/settings/speed", SpeedPage),
    page("/settings/queue", QueuePage),
    page("/settings/seeding", SeedingPage),
    page("/settings/connection", ConnectionPage),
    page("/settings/vpn", VpnPage),
    page("/settings/notifications", NotificationsPage),
    page("/settings/appearance", AppearancePage),
    securityRoute,
    page("/system/logs", LogsPage),
    page("/system/backup", BackupPage),
  ]),
];

// Development only: every building block in both themes. Vite leaves this
// out of the production build (import.meta.env.DEV is false there).
const devRoutes = import.meta.env.DEV
  ? [
      createRoute({
        getParentRoute: () => rootRoute,
        path: "/dev/components",
        component: lazyRouteComponent(() => import("@/pages/dev/ComponentsPage"), "ComponentsPage"),
      }),
    ]
  : [];

const routeTree = rootRoute.addChildren([
  loginRoute,
  appRoute.addChildren([indexRoute, ...settingsRoutes]),
  ...devRoutes,
]);

export function makeRouter(queryClient: QueryClient, history?: RouterHistory) {
  return createRouter({
    routeTree,
    context: { queryClient },
    basepath: urlBase() || "/",
    history,
    defaultPreload: "intent",
  });
}

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof makeRouter>;
  }
}

function NotFound() {
  return (
    <main className="flex h-full flex-col items-center justify-center gap-3 px-4 text-center">
      <h1 className="m-0 text-lg font-semibold">There's no page here</h1>
      <Link to="/" className="font-medium text-accent-text">
        Back to torrents
      </Link>
    </main>
  );
}
