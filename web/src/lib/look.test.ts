import { readdirSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import {
  accentVars,
  contrast,
  defaults,
  headingFonts,
  interfaceFonts,
  lookVars,
  type Mode,
  managedVars,
  nudge,
  numberFonts,
  resolveLook,
} from "@/lib/look";
import { applyAppearance } from "@/lib/theme";

// Vitest runs from web/ (and CSS imports are switched off in its config).
const css = readFileSync(resolve(process.cwd(), "src/styles/tokens.css"), "utf8").replace(
  /\/\*[\s\S]*?\*\//g,
  "",
);

/** tokens.css, read into { mode: { --name: value } }; light inherits from dark. */
function readTokens() {
  const out: Record<Mode, Record<string, string>> = { dark: {}, light: {} };
  for (const m of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const mode = (m[1] ?? "").includes(".light") ? "light" : "dark";
    for (const d of (m[2] ?? "").matchAll(/(--[\w-]+):\s*([^;]+);/g)) {
      if (d[1] && d[2]) out[mode][d[1]] = d[2].trim();
    }
  }
  out.light = { ...out.dark, ...out.light };
  return out;
}

const tokens = readTokens();
const modes: Mode[] = ["dark", "light"];

/** Opaque colours only: a translucent --ok-bg and the like are checked on top of the panel below. */
const hex = (v: string | undefined) => (v?.startsWith("#") ? v : undefined);

describe("the palettes in tokens.css", () => {
  for (const mode of modes) {
    const t = tokens[mode];
    const bgs = ["--bg", "--panel", "--panel-2"].map((k) => [k, hex(t[k])] as const);

    it(`${mode}: the surfaces written in look.ts are the ones in tokens.css`, () => {
      const s = defaults.surfaces[mode];
      expect(s.bg).toBe(t["--bg"]);
      expect(s.panel).toBe(t["--panel"]);
      expect(s.panel2).toBe(t["--panel-2"]);
      expect(s.accent).toBe(t["--accent"]);
    });

    it(`${mode}: the default fonts and corners in tokens.css are the ones look.ts applies`, () => {
      const v = lookVars({}, mode);
      for (const name of [
        "--ff-sans",
        "--ff-display",
        "--ff-mono",
        "--r-xs",
        "--r-sm",
        "--r-md",
        "--r-lg",
        "--r-xl",
      ]) {
        expect(t[name]?.replaceAll('"', "'"), name).toBe(v[name]?.replaceAll('"', "'"));
      }
    });

    it(`${mode}: text is readable on every surface`, () => {
      const need: [string, number][] = [
        ["--fg", 7],
        ["--fg-2", 4.5],
        ["--fg-3", 4.5],
        ["--accent-text", 4.5],
        ["--ok", 4.5],
        ["--warn", 4.5],
        ["--bad", 4.5],
        ["--info", 4.5],
      ];
      for (const [name, min] of need) {
        for (const [bgName, bg] of bgs) {
          const fg = hex(t[name]);
          if (!fg || !bg) throw new Error(`${mode}: ${name} or ${bgName} isn't a #colour`);
          expect(contrast(fg, bg), `${name} on ${bgName}`).toBeGreaterThanOrEqual(min);
        }
      }
    });

    it(`${mode}: the ink on the accent is readable`, () => {
      const ink = hex(t["--ink"]) ?? "";
      const accent = hex(t["--accent"]) ?? "";
      expect(contrast(ink, accent), "ink on accent").toBeGreaterThanOrEqual(4.5);
    });

    it(`${mode}: the accent and the lines can be seen`, () => {
      const accent = hex(t["--accent"]) ?? "";
      for (const [name, bg] of bgs) {
        if (bg) expect(contrast(accent, bg), `accent on ${name}`).toBeGreaterThanOrEqual(3);
      }
    });

    it(`${mode}: the logo's eclipse has its colour`, () => {
      expect(t["--logo-shadow"]).toBeTruthy();
    });
  }

  it("has one palette pair: the dark base and its light override, for the page or a piece of it", () => {
    const selectors = [...css.matchAll(/([^{}]+)\{/g)].map((m) => (m[1] ?? "").trim());
    expect(selectors).toEqual([":root,\n.dark", ":root.light,\n.light"]);
  });
});

describe("components", () => {
  it("take their colours from the tokens, never hard-coded (or an accent couldn't change them)", () => {
    const dir = resolve(process.cwd(), "src");
    const files = readdirSync(dir, { recursive: true, encoding: "utf8" }).filter(
      (f) => f.endsWith(".tsx") && !f.endsWith(".test.tsx"),
    );
    // A black shadow is no colour.
    const offenders: string[] = [];
    for (const f of files) {
      const text = readFileSync(resolve(dir, f), "utf8");
      for (const m of text.matchAll(/#[0-9a-fA-F]{6}\b|rgba?\((?!0,\s*0,\s*0,)[^)]*\)/g)) {
        offenders.push(`${f}: ${m[0]}`);
      }
    }
    expect(offenders).toEqual([]);
  });
});

describe("fonts", () => {
  it("every font offered is bundled (src/styles/fonts.ts), and every bundled one is offered", () => {
    const fontsTs = readFileSync(resolve(process.cwd(), "src/styles/fonts.ts"), "utf8");
    const bundled = new Set<string>();
    for (const m of fontsTs.matchAll(/import "(@fontsource\/[\w-]+)\/(latin-[\w-]+\.css)";/g)) {
      const fontCss = readFileSync(
        resolve(process.cwd(), "node_modules", m[1] ?? "", m[2] ?? ""),
        "utf8",
      );
      const family = /font-family: '([^']+)'/.exec(fontCss)?.[1];
      if (family) bundled.add(family);
    }
    const offered = new Set<string>();
    for (const f of [...interfaceFonts, ...headingFonts, ...numberFonts]) {
      const first = f.stack?.match(/^"([^"]+)"/)?.[1]; // device and "same as" choices have none
      if (first) offered.add(first);
    }
    expect([...offered].sort()).toEqual([...bundled].sort());
    expect(offered.size).toBe(10);
  });
});

describe("accent colours", () => {
  // A spread of colours, including the awkward ones (near white, near black, mid greys).
  const colours: string[] = [
    "#ffffff",
    "#000000",
    "#808080",
    "#ffff00",
    "#00ffff",
    "#0000ff",
    "#101010",
    "#f0f0f0",
  ];
  let seed = 7;
  const rnd = () => {
    seed = (seed * 1664525 + 1013904223) % 4294967296;
    return seed / 4294967296;
  };
  for (let i = 0; i < 200; i++) {
    colours.push(
      `#${[0, 1, 2]
        .map(() =>
          Math.floor(rnd() * 256)
            .toString(16)
            .padStart(2, "0"),
        )
        .join("")}`,
    );
  }

  it("any colour comes out visible, with readable text and ink, light and dark", () => {
    for (const mode of modes) {
      const s = defaults.surfaces[mode];
      const surfaces = [s.bg, s.panel, s.panel2];
      for (const c of colours) {
        const v = accentVars(c, mode);
        const mark = v["--accent"] ?? "";
        const text = v["--accent-text"] ?? "";
        const ink = v["--ink"] ?? "";
        for (const surface of surfaces) {
          expect(contrast(mark, surface), `${c} as the accent (${mode})`).toBeGreaterThanOrEqual(3);
          expect(contrast(text, surface), `${c} as accent text (${mode})`).toBeGreaterThanOrEqual(
            4.5,
          );
        }
        expect(contrast(ink, mark), `ink on ${c} (${mode})`).toBeGreaterThanOrEqual(4.5);
      }
    }
  });

  it("leaves a colour that already works alone", () => {
    expect(nudge("#c8391a", ["#faf6ec"], "light", 3)).toBe("#c8391a");
  });
});

describe("resolving a saved look", () => {
  it("falls back to the defaults for nothing, or for anything unknown", () => {
    const plain = resolveLook(undefined);
    expect(plain).toMatchObject({
      accent: null,
      corners: "sharp",
      fontInterface: "instrument-sans",
    });
    // Saved by a newer or damaged client: never an error, just the defaults.
    const odd = resolveLook({ accent: "red", corners: "pointy", fontInterface: "comic" } as never);
    expect(odd).toEqual(plain);
  });

  it("takes the person's choices over the defaults", () => {
    expect(resolveLook({ corners: "round", fontNumbers: "device" })).toMatchObject({
      corners: "round",
      fontNumbers: "device",
      fontInterface: "instrument-sans",
    });
  });

  it("sets no accent variables unless an accent was chosen", () => {
    const none = lookVars({}, "light");
    expect(none["--accent"]).toBeUndefined();
    expect(none["--ff-sans"]).toContain("Instrument Sans");
    expect(lookVars({ accent: "#1f5fa8" }, "light")["--accent"]).toBe("#1f5fa8");
  });

  it("'same as the interface' follows the interface font", () => {
    const v = lookVars(
      { fontInterface: "ibm-plex-sans", fontHeadings: "interface", fontNumbers: "interface" },
      "dark",
    );
    expect(v["--ff-display"]).toBe(v["--ff-sans"]);
    expect(v["--ff-mono"]).toBe(v["--ff-sans"]);
    expect(v["--ff-sans"]).toContain("IBM Plex Sans");
  });

  it("scales the corners", () => {
    expect(lookVars({ corners: "sharp" }, "light")["--r-lg"]).toBe("4px");
    expect(lookVars({ corners: "round" }, "light")["--r-lg"]).toBe("20px");
  });
});

describe("applying a look to the page", () => {
  afterEach(() => {
    const root = document.documentElement;
    root.removeAttribute("style");
    root.classList.remove("light");
    localStorage.clear();
  });

  it("sets the mode and the variables, and remembers them for the next load", () => {
    applyAppearance("dark", { accent: "#3b82f6", corners: "round" });
    const root = document.documentElement;
    expect(root.classList.contains("light")).toBe(false);
    expect(root.style.getPropertyValue("--accent")).toBe("#3b82f6");
    expect(root.style.getPropertyValue("--r-md")).toBe("14px");
    const saved = JSON.parse(localStorage.getItem("umbra.look") ?? "{}");
    expect(saved.light["--accent"]).toBeTruthy();
    expect(saved.dark["--accent"]).toBe("#3b82f6");
    expect(localStorage.getItem("umbra.theme")).toBe("dark");
  });

  it("clears an accent that is no longer chosen, so the default shows", () => {
    applyAppearance("light", { accent: "#1f5fa8" });
    expect(document.documentElement.style.getPropertyValue("--accent")).toBe("#1f5fa8");
    applyAppearance("light", {});
    for (const name of ["--accent", "--accent-text", "--ink", "--grad", "--sel"]) {
      expect(document.documentElement.style.getPropertyValue(name), name).toBe("");
    }
    expect(managedVars).toContain("--accent");
  });
});
