/**
 * Applies a person's appearance to the page: the mode (light, dark, or
 * "system" to follow the device) and the look (preset, accent, fonts,
 * corners; see look.ts). Both are saved with the user's preferences on the
 * server; the copies in localStorage only let index.html apply them before
 * the first paint (keep that script in step with this file).
 */
import { type Look, lookVars, managedVars, resolveLook } from "@/lib/look";

export type Theme = "dark" | "light" | "system";

/** New installs start light (Dan, 2026-11-03; before that, dark). */
export const defaultTheme: Theme = "light";

const themeKey = "umbra.theme";
const lookKey = "umbra.look";

function isLight(theme: Theme): boolean {
  return (
    theme === "light" ||
    (theme === "system" && window.matchMedia?.("(prefers-color-scheme: light)").matches)
  );
}

export function applyAppearance(theme: Theme, look: Look | undefined) {
  const root = document.documentElement;
  const light = isLight(theme);
  root.classList.toggle("light", light);

  const resolved = resolveLook(look);
  root.dataset.look = resolved.preset;
  const vars = lookVars(look, light ? "light" : "dark");
  for (const name of managedVars) {
    const value = vars[name];
    if (value) root.style.setProperty(name, value);
    else root.style.removeProperty(name);
  }

  try {
    localStorage.setItem(themeKey, theme);
    // Both modes, so index.html can pick one when the device decides.
    localStorage.setItem(
      lookKey,
      JSON.stringify({
        look: resolved.preset,
        light: lookVars(look, "light"),
        dark: lookVars(look, "dark"),
      }),
    );
  } catch {
    // Private windows may refuse storage; the appearance still applies now.
  }
}
