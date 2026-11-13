import type { components } from "@/api/schema";

/** Why torrents are held (the API's `heldReason` / `vpnHeldReason`). */
export type HeldReason = components["schemas"]["VpnHeldReason"];

/** What the page says about a hold, and what it offers. */
export type HeldWords = {
  title: string;
  banner: string;
  detail: string;
  /**
   * The text beside "Start without VPN", or null where starting without
   * one does nothing (a saved VPN that can't be used holds until it's
   * fixed), so the button isn't offered.
   */
  startWithout: string | null;
};

/**
 * The words for a hold, by its reason. A new install held until a VPN is
 * set up (UMBRA_HOLD_UNTIL_VPN, the Mac app: `noVpnYet`) never had a VPN,
 * and a saved VPN that can't be used (`vpnUnusable`) wasn't removed, so
 * "the VPN was removed" would be untrue for both. A server too old to send
 * a reason gets the wording it always had.
 */
export function heldWords(reason?: HeldReason): HeldWords {
  switch (reason) {
    case "noVpnYet":
      return {
        title: "Held: no VPN yet",
        banner:
          "No VPN is set up yet: all torrents are stopped until you add one or choose to start without it.",
        detail:
          "No VPN is set up yet, so torrents are held and nothing has gone out to the network. Add a VPN config, or start without one.",
        startWithout:
          "Torrents are held because no VPN is set up yet. Your real IP address will be visible to peers.",
      };
    case "vpnUnusable":
      return {
        title: "Held: VPN can't be used",
        banner:
          "The saved VPN can't be used: all torrents are stopped until you fix or replace it.",
        detail:
          "The saved VPN can't be used, so torrents are held and your real IP is never exposed. Fix or replace it in VPN settings.",
        startWithout: null,
      };
    default:
      return {
        title: "Held: VPN removed",
        banner:
          "The VPN was removed: all torrents are stopped until you choose to start without it.",
        detail:
          "The VPN config was removed, so torrents are held and your real IP is never exposed.",
        startWithout:
          "Torrents are held because the VPN was removed. Your real IP address will be visible to peers.",
      };
  }
}
