import type { AuthState } from "@/api/client";

/**
 * Where the page is running: a browser, or the window of a desktop app
 * (umbra-desktop). The one place that knows; everything else asks
 * `platform()` for the difference it cares about, never "is this the app?".
 *
 * Decided from GET /auth/state before anything is drawn (router.tsx). The
 * server answers `via: "launch"` only to the app that started it, so a
 * browser can't switch this on, and there is no setting for it.
 */
export type Platform = {
  /**
   * People sign in here: the sign-in page, Settings → Security, "Sign out".
   * The app signs its own window in, and only this computer can use it.
   */
  signIn: boolean;
  /** Ask about a VPN on a full screen while a new install is held for one. */
  firstLaunch: boolean;
};

const browser: Platform = { signIn: true, firstLaunch: false };
const desktop: Platform = { signIn: false, firstLaunch: true };

let current = browser;

export const platform = (): Platform => current;

/**
 * Once the app's window, always the app's window: when its session ends
 * (Umbra restarting), the state no longer says `launch`, and the page must
 * not turn into a browser's with a sign-in form nobody has a password for.
 */
export function choosePlatform(state: AuthState) {
  if (state.authenticated && state.via === "launch") current = desktop;
}

/** For tests: back to a page that has just opened. */
export function resetPlatform() {
  current = browser;
}
