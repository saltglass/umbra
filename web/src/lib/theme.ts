/**
 * Applies a person's appearance to the page: the mode (light, dark, or
 * "system" to follow the device) and the person's look (accent, fonts,
 * corners; see look.ts). Both are saved with the user's preferences on the
 * server; the copies in localStorage only let index.html apply them before
 * the first paint (keep that script in step with this file).
 */
import { type Look, lookVars, managedVars } from "@/lib/look";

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

  // Pages saved before 0.2.0 may still name a look; there's only one now.
  delete root.dataset.look;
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
      JSON.stringify({ light: lookVars(look, "light"), dark: lookVars(look, "dark") }),
    );
  } catch {
    // Private windows may refuse storage; the appearance still applies now.
  }
}
