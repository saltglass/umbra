import { readdirSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import {
  accentVars,
  contrast,
  headingFonts,
  interfaceFonts,
  type LookPreset,
  lookVars,
  type Mode,
  managedVars,
  nudge,
  numberFonts,
  presets,
  resolveLook,
} from "@/lib/look";
import { applyAppearance } from "@/lib/theme";

/** tokens.css, read into { look: { mode: { --name: value } } }. */
function readTokens() {
  // Vitest runs from web/ (and CSS imports are switched off in its config).
  const css = readFileSync(resolve(process.cwd(), "src/styles/tokens.css"), "utf8").replace(
    /\/\*[\s\S]*?\*\//g,
    "",
  );
  const out: Record<string, Record<string, Record<string, string>>> = {
    paper: { dark: {}, light: {} },
    classic: { dark: {}, light: {} },
  };
  for (const m of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const header = m[1] ?? "";
    const look = header.includes('"classic"') ? "classic" : "paper";
    const mode = header.includes(".light") ? "light" : "dark";
    for (const d of (m[2] ?? "").matchAll(/(--[\w-]+):\s*([^;]+);/g)) {
      const slot = out[look]?.[mode];
      if (slot && d[1] && d[2]) slot[d[1]] = d[2].trim();
    }
  }
  // A light palette inherits what it doesn't set from its dark one.
  for (const look of Object.keys(out)) {
    const l = out[look];
    if (l) l.light = { ...l.dark, ...l.light };
  }
  return out;
}

const tokens = readTokens();
const looks = Object.keys(presets) as LookPreset[];
const modes: Mode[] = ["dark", "light"];

/** Opaque colours only: a translucent --ok-bg and the like are checked on top of the panel below. */
const hex = (v: string | undefined) => (v?.startsWith("#") ? v : undefined);

describe("the looks in tokens.css", () => {
  for (const look of looks) {
    for (const mode of modes) {
      const t = tokens[look]?.[mode] ?? {};
      const bgs = ["--bg", "--panel", "--panel-2"].map((k) => [k, hex(t[k])] as const);

      it(`${look} ${mode}: the surfaces written in look.ts are the ones in tokens.css`, () => {
        const s = presets[look].surfaces[mode];
        expect(s.bg).toBe(t["--bg"]);
        expect(s.panel).toBe(t["--panel"]);
        expect(s.panel2).toBe(t["--panel-2"]);
        expect(s.accent).toBe(t["--accent"]);
      });

      it(`${look} ${mode}: its own fonts and corners in tokens.css are the ones look.ts applies`, () => {
        const v = lookVars({ preset: look }, mode);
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

      it(`${look} ${mode}: text is readable on every surface`, () => {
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
            if (!fg || !bg)
              throw new Error(`${look} ${mode}: ${name} or ${bgName} isn't a #colour`);
            expect(contrast(fg, bg), `${name} on ${bgName}`).toBeGreaterThanOrEqual(min);
          }
        }
      });

      it(`${look} ${mode}: the ink on the accent is readable`, () => {
        const ink = hex(t["--ink"]) ?? "";
        const accent = hex(t["--accent"]) ?? "";
        expect(contrast(ink, accent), "ink on accent").toBeGreaterThanOrEqual(4.5);
        if (presets[look].gradient) {
          const end = presets[look].surfaces[mode].accent2;
          expect(contrast(ink, end), "ink on the gradient's far end").toBeGreaterThanOrEqual(4.5);
        }
      });

      it(`${look} ${mode}: the accent and the lines can be seen`, () => {
        const accent = hex(t["--accent"]) ?? "";
        for (const [name, bg] of bgs) {
          if (bg) expect(contrast(accent, bg), `accent on ${name}`).toBeGreaterThanOrEqual(3);
        }
      });
    }
  }
});

describe("tokens.css selectors", () => {
  it("a .dark or .light inside a look never overrides an element with a look of its own", () => {
    const css = readFileSync(resolve(process.cwd(), "src/styles/tokens.css"), "utf8").replace(
      /\/\*[\s\S]*?\*\//g,
      "",
    );
    const nested = [...css.matchAll(/\[data-look="\w+"\] \.(?:dark|light)[^,{]*/g)].map(
      (m) => m[0],
    );
    expect(nested.length).toBe(4);
    for (const sel of nested) expect(sel, sel).toContain(":not([data-look])");
  });
});

describe("components", () => {
  it("take their colours from the tokens, never hard-coded (or a look couldn't change them)", () => {
    const dir = resolve(process.cwd(), "src");
    const files = readdirSync(dir, { recursive: true, encoding: "utf8" }).filter(
      (f) => f.endsWith(".tsx") && !f.endsWith(".test.tsx"),
    );
    // The logo has its own colours in every look; a black shadow is no colour.
    const allowed = new Set(["components/Logo.tsx"]);
    const offenders: string[] = [];
    for (const f of files) {
      if (allowed.has(f.replaceAll("\\", "/"))) continue;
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
      const css = readFileSync(
        resolve(process.cwd(), "node_modules", m[1] ?? "", m[2] ?? ""),
        "utf8",
      );
      const family = /font-family: '([^']+)'/.exec(css)?.[1];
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

  it("any colour comes out visible, with readable text and ink, in every look and mode", () => {
    for (const look of looks) {
      for (const mode of modes) {
        const s = presets[look].surfaces[mode];
        const surfaces = [s.bg, s.panel, s.panel2];
        for (const c of colours) {
          const v = accentVars(c, look, mode);
          const mark = v["--accent"] ?? "";
          const text = v["--accent-text"] ?? "";
          const ink = v["--ink"] ?? "";
          for (const surface of surfaces) {
            expect(
              contrast(mark, surface),
              `${c} as the accent (${look} ${mode})`,
            ).toBeGreaterThanOrEqual(3);
            expect(
              contrast(text, surface),
              `${c} as accent text (${look} ${mode})`,
            ).toBeGreaterThanOrEqual(4.5);
          }
          expect(contrast(ink, mark), `ink on ${c} (${look} ${mode})`).toBeGreaterThanOrEqual(4.5);
          if (presets[look].gradient) expect(contrast(ink, s.accent2)).toBeGreaterThanOrEqual(4.5);
        }
      }
    }
  });

  it("leaves a colour that already works alone", () => {
    expect(nudge("#c8391a", ["#faf6ec"], "light", 3)).toBe("#c8391a");
  });
});

describe("resolving a saved look", () => {
  it("falls back to Paper's defaults for nothing, or for anything unknown", () => {
    const paper = resolveLook(undefined);
    expect(paper).toMatchObject({ preset: "paper", accent: null, corners: "sharp" });
    // Saved by a newer or damaged client: never an error, just the defaults.
    const odd = resolveLook({
      preset: "neon",
      accent: "red",
      corners: "pointy",
      fontInterface: "comic",
    } as never);
    expect(odd).toEqual(paper);
  });

  it("takes Classic's own fonts and corners, and the person's choices over them", () => {
    expect(resolveLook({ preset: "classic" })).toMatchObject({
      fontInterface: "inter",
      fontNumbers: "jetbrains-mono",
      corners: "soft",
    });
    expect(
      resolveLook({ preset: "classic", corners: "round", fontNumbers: "device" }),
    ).toMatchObject({
      corners: "round",
      fontNumbers: "device",
    });
  });

  it("sets no accent variables unless an accent was chosen", () => {
    const none = lookVars({ preset: "paper" }, "light");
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
    root.removeAttribute("data-look");
    root.classList.remove("light");
    localStorage.clear();
  });

  it("sets the look, the mode and the variables, and remembers them for the next load", () => {
    applyAppearance("dark", { preset: "classic", accent: "#3b82f6", corners: "round" });
    const root = document.documentElement;
    expect(root.dataset.look).toBe("classic");
    expect(root.classList.contains("light")).toBe(false);
    expect(root.style.getPropertyValue("--accent")).toBe("#3b82f6");
    expect(root.style.getPropertyValue("--r-md")).toBe("14px");
    const saved = JSON.parse(localStorage.getItem("umbra.look") ?? "{}");
    expect(saved.look).toBe("classic");
    expect(saved.light["--accent"]).toBeTruthy();
    expect(saved.dark["--accent"]).toBe("#3b82f6");
    expect(localStorage.getItem("umbra.theme")).toBe("dark");
  });

  it("clears an accent that is no longer chosen, so the preset's own shows", () => {
    applyAppearance("light", { accent: "#1f5fa8" });
    expect(document.documentElement.style.getPropertyValue("--accent")).toBe("#1f5fa8");
    applyAppearance("light", {});
    for (const name of ["--accent", "--accent-text", "--ink", "--grad", "--sel"]) {
      expect(document.documentElement.style.getPropertyValue(name), name).toBe("");
    }
    expect(managedVars).toContain("--accent");
  });
});
