import { Check } from "lucide-react";
import { type CSSProperties, useEffect, useState } from "react";
import { Row, Section, SettingsPage, useIds } from "@/components/settings/parts";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioItem } from "@/components/ui/radio-group";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { usePreferences } from "@/hooks/preferences";
import {
  accentVars,
  cornerScales,
  deviceSans,
  headingFonts,
  interfaceFonts,
  type Look,
  type LookCorners,
  type LookPreset,
  type Mode,
  numberFonts,
  parseHex,
  presets,
  resolveLook,
} from "@/lib/look";
import type { Theme } from "@/lib/theme";
import { cn } from "@/lib/utils";

const themes: { id: Theme; label: string }[] = [
  { id: "light", label: "Light" },
  { id: "dark", label: "Dark" },
  { id: "system", label: "Match system" },
];

const corners: { id: LookCorners; label: string }[] = [
  { id: "sharp", label: "Sharp" },
  { id: "soft", label: "Soft" },
  { id: "round", label: "Round" },
];

/**
 * Settings → Appearance (M7): the theme, the look (Paper or Classic), and
 * the person's own accent colour, fonts and corners on top of it. Saved
 * with their preferences, so it follows them to other browsers; every
 * change shows at once.
 */
export function AppearancePage() {
  const id = useIds("accent", "iface", "heads", "nums");
  const { preferences, theme, setTheme, update } = usePreferences();
  const look: Look = preferences.look ?? {};
  const r = resolveLook(look);
  const preset = presets[r.preset];
  const setLook = (change: Partial<Look>) => update({ look: { ...look, ...change } });

  return (
    <SettingsPage
      title="Appearance"
      lead="How Umbra looks for you. It's saved to your account, so it follows you to other browsers."
    >
      <Section title="Theme">
        <div className="border-t border-border px-[18px] py-[13px]">
          <RadioGroup
            aria-label="Theme"
            value={theme}
            onValueChange={(v) => setTheme(v as Theme)}
            className="flex-row flex-wrap gap-5"
          >
            {themes.map((t) => (
              <label
                key={t.id}
                htmlFor={`theme-${t.id}`}
                className="flex cursor-pointer items-center gap-2"
              >
                <RadioItem id={`theme-${t.id}`} value={t.id} />
                {t.label}
              </label>
            ))}
          </RadioGroup>
        </div>
      </Section>

      <Section
        title="Look"
        description="Choosing a look puts its own accent, fonts and corners back."
      >
        <div className="border-t border-border px-[18px] py-[13px]">
          <RadioGroup
            aria-label="Look"
            value={r.preset}
            onValueChange={(v) => update({ look: { preset: v as LookPreset } })}
            className="grid gap-3 sm:grid-cols-2"
          >
            {(Object.keys(presets) as LookPreset[]).map((p) => (
              <LookCard key={p} preset={p} />
            ))}
          </RadioGroup>
        </div>
      </Section>

      <Section
        title="Accent colour"
        description="Buttons, progress and the chosen item. Any colour works: Umbra adjusts it where it would be hard to see or read."
      >
        <AccentPicker
          inputId={id.accent}
          preset={r.preset}
          accent={r.accent}
          swatches={preset.swatches}
          onChange={(accent) => setLook({ accent })}
        />
      </Section>

      <Section
        title="Fonts"
        description="Every font is part of Umbra: nothing is fetched from elsewhere."
      >
        <FontRow
          id={id.iface}
          label="Interface"
          help="Menus, the torrent list, everything not below."
          value={r.fontInterface}
          choices={interfaceFonts}
          onChange={(v) => setLook({ fontInterface: v as Look["fontInterface"] })}
        />
        <FontRow
          id={id.heads}
          label="Headings"
          help="Page titles, the sidebar's sections, the chosen torrent's name."
          value={r.fontHeadings}
          choices={headingFonts}
          interfaceStack={stackOf(interfaceFonts, r.fontInterface)}
          onChange={(v) => setLook({ fontHeadings: v as Look["fontHeadings"] })}
        />
        <FontRow
          id={id.nums}
          label="Numbers"
          help="Sizes, speeds, times and the like, in a font whose digits line up."
          value={r.fontNumbers}
          choices={numberFonts}
          interfaceStack={stackOf(interfaceFonts, r.fontInterface)}
          onChange={(v) => setLook({ fontNumbers: v as Look["fontNumbers"] })}
        />
      </Section>

      <Section title="Corners">
        <div className="border-t border-border px-[18px] py-[13px]">
          <RadioGroup
            aria-label="Corners"
            value={r.corners}
            onValueChange={(v) => setLook({ corners: v as LookCorners })}
            className="flex-row flex-wrap gap-5"
          >
            {corners.map((c) => (
              <label
                key={c.id}
                htmlFor={`corners-${c.id}`}
                className="flex cursor-pointer items-center gap-2"
              >
                <RadioItem id={`corners-${c.id}`} value={c.id} />
                <span
                  aria-hidden="true"
                  className="size-5 border-[1.5px] border-fg-3"
                  style={{ borderRadius: cornerScales[c.id][1] }}
                />
                {c.label}
              </label>
            ))}
          </RadioGroup>
        </div>
      </Section>

      <Section title="Preview">
        <Preview />
      </Section>

      <div className="flex justify-end">
        <Button onClick={() => update({ look: { preset: r.preset } })}>
          Put back {preset.label}'s own accent, fonts and corners
        </Button>
      </div>
    </SettingsPage>
  );
}

function stackOf(list: { id: string; stack: string | null }[], id: string): string {
  return list.find((f) => f.id === id)?.stack ?? deviceSans;
}

/** A look, as a card with a glimpse of its colours and type. */
function LookCard({ preset }: { preset: LookPreset }) {
  const p = presets[preset];
  const light = p.surfaces.light;
  const dark = p.surfaces.dark;
  const headingStack =
    p.fontHeadings === "interface"
      ? stackOf(interfaceFonts, p.fontInterface)
      : stackOf(headingFonts, p.fontHeadings);
  return (
    <label
      htmlFor={`look-${preset}`}
      className={cn(
        "flex cursor-pointer flex-col gap-2.5 rounded-md border border-border-2 bg-panel-2 p-3",
        "has-[[data-state=checked]]:border-accent has-[[data-state=checked]]:bg-sel",
      )}
    >
      {/* Its four surfaces, light then dark, with each mode's accent on them. */}
      <span
        aria-hidden="true"
        className="flex h-12 overflow-hidden rounded-sm border border-border"
      >
        {[light, dark].map((s) => (
          <span
            key={s.bg}
            className="flex flex-1 items-end gap-1.5 p-2"
            style={{ background: s.bg }}
          >
            <span className="h-5 flex-1 rounded-xs" style={{ background: s.panel }} />
            <span className="h-5 w-6 rounded-xs" style={{ background: s.accent }} />
          </span>
        ))}
      </span>
      <span className="flex items-center gap-2.5">
        <RadioItem id={`look-${preset}`} value={preset} />
        <span className="min-w-0">
          <span className="block text-base font-semibold" style={{ fontFamily: headingStack }}>
            {p.label}
          </span>
          <span className="block text-[12.5px] text-fg-2">{p.note}</span>
        </span>
      </span>
    </label>
  );
}

/** The accent: the look's six suggestions, the look's own, or any colour. */
function AccentPicker({
  inputId,
  preset,
  accent,
  swatches,
  onChange,
}: {
  inputId: string;
  preset: LookPreset;
  accent: string | null;
  swatches: string[];
  onChange: (accent: string | undefined) => void;
}) {
  const example = swatches[0] ?? "";
  const [text, setText] = useState(accent ?? "");
  const [error, setError] = useState<string>();
  useEffect(() => setText(accent ?? ""), [accent]);

  const commit = () => {
    const v = text.trim().toLowerCase();
    const hex = v.startsWith("#") ? v : `#${v}`;
    if (v === "") {
      setError(undefined);
      onChange(undefined);
    } else if (parseHex(hex)) {
      setError(undefined);
      onChange(hex);
    } else {
      setError(`Use a colour like ${example}: a # and six of 0-9 and a-f.`);
    }
  };

  // Where Umbra had to move the colour, say so (per theme).
  const moved = accent
    ? (["light", "dark"] as Mode[]).filter(
        (m) => accentVars(accent, preset, m)["--accent"] !== accent,
      )
    : [];

  const swatch = (label: string, value: string | undefined, style: CSSProperties) => {
    const chosen = (accent ?? undefined) === value;
    return (
      <button
        key={label}
        type="button"
        aria-label={label}
        aria-pressed={chosen}
        title={label}
        onClick={() => onChange(value)}
        className={cn(
          "flex size-8 cursor-pointer items-center justify-center rounded-sm border border-border-2",
          "focus-visible:shadow-[0_0_0_3px_var(--focus-ring)] focus-visible:outline-none",
          chosen && "ring-2 ring-fg ring-offset-2 ring-offset-panel",
        )}
        style={style}
      >
        {chosen && <Check className="size-4 text-white mix-blend-difference" aria-hidden="true" />}
      </button>
    );
  };

  return (
    <>
      <div className="flex flex-wrap items-center gap-2.5 border-t border-border px-[18px] py-[13px]">
        {swatch(`${presets[preset].label}'s own`, undefined, {
          background: "var(--panel-2)",
          backgroundImage:
            "linear-gradient(135deg, transparent 46%, var(--fg-3) 46%, var(--fg-3) 54%, transparent 54%)",
        })}
        {swatches.map((s) => swatch(s, s, { background: s }))}
      </div>
      <Row
        label="Your own colour"
        help={
          moved.length > 0
            ? `Shown a little ${moved.length === 2 ? "differently in both themes" : `${moved[0] === "light" ? "darker in the light" : "lighter in the dark"} theme`}, so it stays easy to see and read.`
            : "A colour from the picker, or typed as #rrggbb. Empty is the look's own."
        }
        error={error}
        htmlFor={inputId}
      >
        <input
          type="color"
          aria-label="Pick a colour"
          value={accent ?? example}
          onChange={(e) => onChange(e.target.value)}
          className="h-[30px] w-10 cursor-pointer rounded-sm border border-border-2 bg-panel p-0.5"
        />
        <Input
          id={inputId}
          value={text}
          placeholder={example}
          spellCheck={false}
          className="w-28 font-mono"
          aria-invalid={!!error}
          aria-describedby={error ? `${inputId}-error` : undefined}
          onChange={(e) => setText(e.target.value)}
          onBlur={commit}
          onKeyDown={(e) => {
            if (e.key === "Enter") commit();
          }}
        />
      </Row>
    </>
  );
}

/** One font slot: a list of fonts, each shown in its own face. */
function FontRow({
  id,
  label,
  help,
  value,
  choices,
  interfaceStack,
  onChange,
}: {
  id: string;
  label: string;
  help: string;
  value: string;
  choices: { id: string; label: string; stack: string | null }[];
  /** What "Same as the interface" looks like. */
  interfaceStack?: string;
  onChange: (v: string) => void;
}) {
  const face = (stack: string | null) => ({ fontFamily: stack ?? interfaceStack });
  const current = choices.find((c) => c.id === value);
  return (
    <Row label={label} help={help} htmlFor={id}>
      <Select value={value} onValueChange={onChange}>
        <SelectTrigger id={id} className="w-60" style={face(current?.stack ?? null)}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {choices.map((c) => (
            <SelectItem key={c.id} value={c.id} style={face(c.stack)}>
              {c.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </Row>
  );
}

/** A torrent row and a heading drawn with the current choices. */
function Preview() {
  return (
    <div className="border-t border-border px-[18px] py-4">
      <div className="font-display text-[19px] font-semibold italic">Downloading</div>
      <div className="mt-3 flex items-center gap-4 border-y border-border py-2.5">
        <div className="min-w-0 flex-1">
          <div className="truncate font-medium">debian-13.1.0-amd64-DVD-1.iso</div>
          <div className="mt-1.5 h-[3px] bg-track">
            <div className="h-[3px] w-[62%] bg-accent" />
          </div>
        </div>
        <span className="font-mono text-xs text-fg-2">3.98 GB</span>
        <span className="font-mono text-xs">4.8 MB/s</span>
        <span className="font-mono text-xs text-fg-2">6m</span>
      </div>
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <Button variant="primary">Add torrent</Button>
        <Button>Pause</Button>
        <span className="text-accent-text">A link in the accent</span>
      </div>
    </div>
  );
}
