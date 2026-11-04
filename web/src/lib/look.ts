/**
 * Umbra's look: one design (warm paper and ink, light or dark) with a
 * person's own choices on top (accent colour, three fonts, corner style),
 * saved with their preferences. The palettes themselves are in
 * src/styles/tokens.css; this file holds what the code needs to know about
 * them (the surfaces an accent must be readable on), the defaults, the
 * fonts and corner scales on offer, and the sums that keep any accent
 * colour visible and its text readable. `look.test.ts` checks the contrast
 * of every colour pair, and that the surfaces written here are the ones in
 * tokens.css.
 *
 * (Until 0.2.0 there was a second look, "Classic"; a saved `preset` is
 * now ignored.)
 */
import type { components } from "@/api/schema";

export type Look = components["schemas"]["Look"];
export type LookCorners = components["schemas"]["LookCorners"];
export type FontInterface = components["schemas"]["FontInterface"];
export type FontHeadings = components["schemas"]["FontHeadings"];
export type FontNumbers = components["schemas"]["FontNumbers"];
export type Mode = "light" | "dark";

/* ---------- colour sums (WCAG 2.x) ---------- */

type RGB = [number, number, number];

export function parseHex(hex: string): RGB | null {
  if (!/^#[0-9a-f]{6}$/i.test(hex)) return null;
  const n = Number.parseInt(hex.slice(1), 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
}

export function toHex([r, g, b]: RGB): string {
  return `#${[r, g, b].map((v) => Math.round(v).toString(16).padStart(2, "0")).join("")}`;
}

function luminance([r, g, b]: RGB): number {
  const lin = (v: number) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

/** The WCAG contrast ratio between two #rrggbb colours (1 to 21). */
export function contrast(a: string, b: string): number {
  const la = luminance(parseHex(a) ?? [0, 0, 0]);
  const lb = luminance(parseHex(b) ?? [0, 0, 0]);
  const [hi, lo] = la > lb ? [la, lb] : [lb, la];
  return (hi + 0.05) / (lo + 0.05);
}

function mix(hex: string, toward: RGB, t: number): string {
  const [r, g, b] = parseHex(hex) ?? BLACK;
  return toHex([r + (toward[0] - r) * t, g + (toward[1] - g) * t, b + (toward[2] - b) * t]);
}

const BLACK: RGB = [0, 0, 0];
const WHITE: RGB = [255, 255, 255];

/**
 * `color`, moved toward black (on a light page) or white (on a dark one)
 * just far enough to reach `target` contrast against every surface. A
 * colour that already does is returned unchanged.
 */
export function nudge(color: string, surfaces: string[], mode: Mode, target: number): string {
  const toward = mode === "light" ? BLACK : WHITE;
  const ok = (c: string) => surfaces.every((s) => contrast(c, s) >= target);
  for (let t = 0; t <= 1.0001; t += 0.02) {
    const c = t === 0 ? color.toLowerCase() : mix(color, toward, t);
    if (ok(c)) return c;
  }
  return toHex(toward);
}

/** Whichever of white and `dark` reads better on every one of `fills`. */
export function inkOn(fills: string[], dark: string): string {
  const worst = (ink: string) => Math.min(...fills.map((f) => contrast(ink, f)));
  return worst("#ffffff") >= worst(dark) ? "#ffffff" : dark;
}

/**
 * The accent as a mark and as a fill: `color`, moved toward black or white
 * by the smallest step (either way, nearest first) that makes it
 * visible on every surface (3:1) and lets white or `dark` ink read on it
 * and on `otherFills` (4.5:1). A colour that already does is returned
 * unchanged. Some luminance always satisfies both, so this ends.
 */
export function fitMark(
  color: string,
  surfaces: string[],
  otherFills: string[],
  dark: string,
): string {
  const ok = (c: string) =>
    surfaces.every((s) => contrast(c, s) >= 3) &&
    Math.min(...[c, ...otherFills].map((f) => contrast(inkOn([c, ...otherFills], dark), f))) >= 4.5;
  if (ok(color)) return color.toLowerCase();
  for (let t = 0.02; t <= 1.0001; t += 0.02) {
    for (const toward of [BLACK, WHITE]) {
      const c = mix(color, toward, t);
      if (ok(c)) return c;
    }
  }
  return color.toLowerCase();
}

/* ---------- the defaults ---------- */

/** The surfaces text and marks sit on, per mode: these mirror tokens.css. */
export type Surfaces = {
  bg: string;
  panel: string;
  panel2: string;
  /** The default accent in this mode (as tokens.css has it). */
  accent: string;
  inkDark: string;
};

/** What a person who has chosen nothing gets, and what "Put back" restores. */
export const defaults: {
  corners: LookCorners;
  fontInterface: FontInterface;
  fontHeadings: FontHeadings;
  fontNumbers: FontNumbers;
  surfaces: Record<Mode, Surfaces>;
  swatches: string[];
} = {
  corners: "sharp",
  fontInterface: "instrument-sans",
  fontHeadings: "newsreader",
  fontNumbers: "spline-sans-mono",
  surfaces: {
    light: {
      bg: "#f3eee3",
      panel: "#faf6ec",
      panel2: "#ece5d6",
      accent: "#c8391a",
      inkDark: "#1a0f0b",
    },
    dark: {
      bg: "#14120f",
      panel: "#1b1813",
      panel2: "#211e18",
      accent: "#ff7a59",
      inkDark: "#1a0f0b",
    },
  },
  swatches: ["#c8391a", "#1f5fa8", "#1f7a4d", "#7a3b8f", "#a96a00", "#475569"],
};

/* ---------- fonts and corners on offer ---------- */

const sans = (name: string) => `"${name}", system-ui, -apple-system, "Segoe UI", sans-serif`;
const serif = (name: string) => `"${name}", Georgia, "Times New Roman", serif`;
const mono = (name: string) => `"${name}", ui-monospace, Menlo, Consolas, monospace`;

export const deviceSans = "system-ui, -apple-system, 'Segoe UI', sans-serif";
export const deviceSerif = "ui-serif, Georgia, 'Times New Roman', serif";
export const deviceMono = "ui-monospace, 'SF Mono', Menlo, Consolas, monospace";

type FontChoice<Id extends string> = { id: Id; label: string; stack: string | null };

/** `stack: null` means "the Interface font", whatever it is. */
export const interfaceFonts: FontChoice<FontInterface>[] = [
  { id: "instrument-sans", label: "Instrument Sans", stack: sans("Instrument Sans") },
  { id: "inter", label: "Inter", stack: sans("Inter") },
  { id: "ibm-plex-sans", label: "IBM Plex Sans", stack: sans("IBM Plex Sans") },
  { id: "source-sans-3", label: "Source Sans 3", stack: sans("Source Sans 3") },
  { id: "device", label: "Your device's font", stack: deviceSans },
];

export const headingFonts: FontChoice<FontHeadings>[] = [
  { id: "newsreader", label: "Newsreader", stack: serif("Newsreader") },
  { id: "source-serif-4", label: "Source Serif 4", stack: serif("Source Serif 4") },
  { id: "fraunces", label: "Fraunces", stack: serif("Fraunces") },
  { id: "interface", label: "Same as the interface", stack: null },
  { id: "device", label: "Your device's serif", stack: deviceSerif },
];

export const numberFonts: FontChoice<FontNumbers>[] = [
  { id: "spline-sans-mono", label: "Spline Sans Mono", stack: mono("Spline Sans Mono") },
  { id: "jetbrains-mono", label: "JetBrains Mono", stack: mono("JetBrains Mono") },
  { id: "ibm-plex-mono", label: "IBM Plex Mono", stack: mono("IBM Plex Mono") },
  { id: "interface", label: "Same as the interface", stack: null },
  { id: "device", label: "Your device's mono", stack: deviceMono },
];

/** Corner radii in px for each step (xs chips, sm buttons, md menus, lg cards, xl sheets). */
export const cornerScales: Record<LookCorners, [number, number, number, number, number]> = {
  sharp: [1, 2, 3, 4, 6],
  soft: [4, 7, 10, 14, 20],
  round: [6, 10, 14, 20, 28],
};

/* ---------- resolving a look into CSS variables ---------- */

export type ResolvedLook = {
  accent: string | null;
  corners: LookCorners;
  fontInterface: FontInterface;
  fontHeadings: FontHeadings;
  fontNumbers: FontNumbers;
};

const pick = <T extends { id: string }>(list: T[], id: unknown): T | undefined =>
  list.find((f) => f.id === id);

/** What a saved look means: anything missing or unknown falls back to the defaults. */
export function resolveLook(look: Look | undefined): ResolvedLook {
  const p = defaults;
  const pickId = <T extends { id: string }>(list: T[], id: unknown, fallback: string) =>
    (pick(list, id) ?? pick(list, fallback) ?? list[0])?.id ?? fallback;
  return {
    accent: look?.accent && parseHex(look.accent) ? look.accent.toLowerCase() : null,
    corners: look?.corners && look.corners in cornerScales ? look.corners : p.corners,
    fontInterface: pickId(interfaceFonts, look?.fontInterface, p.fontInterface) as FontInterface,
    fontHeadings: pickId(headingFonts, look?.fontHeadings, p.fontHeadings) as FontHeadings,
    fontNumbers: pickId(numberFonts, look?.fontNumbers, p.fontNumbers) as FontNumbers,
  };
}

/** The CSS variables an accent colour sets on <html> for one mode. */
export function accentVars(accent: string, mode: Mode): Record<string, string> {
  const s = defaults.surfaces[mode];
  const surfaces = [s.bg, s.panel, s.panel2];
  // The colour itself (a progress line, a selection edge, a button fill)
  // must be visible, and its ink readable.
  const mark = fitMark(accent, surfaces, [], s.inkDark);
  // Text in the accent (links, the active item) must be readable: 4.5:1.
  const text = nudge(mark, surfaces, mode, 4.5);
  const ink = inkOn([mark], s.inkDark);
  const rgb = parseHex(mark) ?? BLACK;
  const alpha = (a: number) => `rgba(${rgb.join(", ")}, ${a})`;
  return {
    "--accent": mark,
    "--accent-text": text,
    "--ink": ink,
    "--grad": `linear-gradient(90deg, ${mark}, ${mark})`,
    "--sel": alpha(mode === "light" ? 0.1 : 0.15),
    "--sel-line": mark,
    "--focus-ring": alpha(0.25),
  };
}

/** Every CSS variable a look sets on <html> for one mode (the rest come from tokens.css). */
export function lookVars(look: Look | undefined, mode: Mode): Record<string, string> {
  const r = resolveLook(look);
  const iface = interfaceFonts.find((f) => f.id === r.fontInterface)?.stack ?? deviceSans;
  const stackOf = (list: FontChoice<string>[], id: string) =>
    list.find((f) => f.id === id)?.stack ?? iface;
  const [xs, sm, md, lg, xl] = cornerScales[r.corners];
  return {
    "--ff-sans": iface,
    "--ff-display": stackOf(headingFonts, r.fontHeadings),
    "--ff-mono": stackOf(numberFonts, r.fontNumbers),
    "--r-xs": `${xs}px`,
    "--r-sm": `${sm}px`,
    "--r-md": `${md}px`,
    "--r-lg": `${lg}px`,
    "--r-xl": `${xl}px`,
    ...(r.accent ? accentVars(r.accent, mode) : {}),
  };
}

/** Every variable `lookVars` can set, so applying a look can clear the ones it no longer sets. */
export const managedVars = [
  "--ff-sans",
  "--ff-display",
  "--ff-mono",
  "--r-xs",
  "--r-sm",
  "--r-md",
  "--r-lg",
  "--r-xl",
  "--accent",
  "--accent-text",
  "--ink",
  "--grad",
  "--sel",
  "--sel-line",
  "--focus-ring",
];
