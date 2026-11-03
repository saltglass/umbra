import { useSyncExternalStore } from "react";

/**
 * Whether the screen is phone-sized (narrower than 768px, Tailwind's md),
 * where the main screen swaps the table for cards and the bottom panel
 * for a full-screen detail (the design's Phone artboard).
 */
const query = "(max-width: 767px)";

function subscribe(onChange: () => void) {
  if (typeof window.matchMedia !== "function") return () => {};
  const m = window.matchMedia(query);
  m.addEventListener("change", onChange);
  return () => m.removeEventListener("change", onChange);
}

export function useIsPhone(): boolean {
  return useSyncExternalStore(
    subscribe,
    () => typeof window.matchMedia === "function" && window.matchMedia(query).matches,
    () => false,
  );
}
