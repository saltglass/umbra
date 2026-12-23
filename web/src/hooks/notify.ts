import { toast } from "sonner";
import { bytes } from "@/lib/format";
import { platform } from "@/platform";
import type { Finished } from "./feed";

/**
 * "Download finished": a toast, and a browser notification while the page
 * is in the background. Permission is asked for once, politely: the first
 * finished download's toast offers it (docs/ui-plan.md), and the answer
 * is the browser's to remember.
 */
const askedKey = "umbra.notifyAsked";

function asked(): boolean {
  try {
    return localStorage.getItem(askedKey) === "yes";
  } catch {
    return true; // can't remember asking: don't nag
  }
}

export function downloadFinished(f: Finished) {
  const description = `${f.name} · ${bytes(f.size)}`;
  const canNotify =
    platform().browserOffers && typeof Notification !== "undefined" && window.isSecureContext;
  if (canNotify && Notification.permission === "granted" && document.hidden) {
    new Notification("Download finished", { body: description, tag: f.hash });
  }
  const offer = canNotify && Notification.permission === "default" && !asked();
  toast("Download finished", {
    description,
    action: offer
      ? {
          label: "Notify me",
          onClick: () => {
            try {
              localStorage.setItem(askedKey, "yes");
            } catch {}
            void Notification.requestPermission();
          },
        }
      : undefined,
  });
}
