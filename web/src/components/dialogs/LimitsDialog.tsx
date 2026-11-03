import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { toast } from "sonner";
import { api, RequestError, unwrap } from "@/api/client";
import type { components } from "@/api/schema";
import { downloadsQuery } from "@/components/shell/Toolbar";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogBody,
  DialogClose,
  DialogContent,
  DialogFooter,
  DialogHeader,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/misc";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { errorText, limitsQuery, seedingQuery } from "@/hooks/torrents";
import type { Torrent } from "@/lib/torrents";

type Category = components["schemas"]["Category"];

/**
 * The Limits dialogs (M4; not drawn in the design, built with its dialog
 * parts): a torrent's own limits (from its right-click menu, several at
 * once) and a category's (from Settings → Downloads). Both use the same
 * fields. A seed goal can follow what's above it (the category, else
 * Settings → Seeding), be none, or be its own; a speed is its own or, when
 * empty, follows its category.
 */

/** A seed goal: null follows, a negative one is none, else the goal. */
type Goal = number | null | undefined;
type GoalField = "ratio" | "seedingMinutes" | "inactiveMinutes";
type SpeedField = "downloadLimitKBs" | "uploadLimitKBs";

/** What a field gets when it follows: the value (null: none) and from where. */
type Inherited = { value: number | null; from: string };

const goals: { field: GoalField; label: string; unit: string; help: string }[] = [
  {
    field: "ratio",
    label: "Seed ratio",
    unit: "",
    help: "Uploaded divided by downloaded.",
  },
  {
    field: "seedingMinutes",
    label: "Seeding time",
    unit: "hours",
    help: "How long it seeds in all.",
  },
  {
    field: "inactiveMinutes",
    label: "Inactive for",
    unit: "min",
    help: "Seeding with nothing uploaded for this long.",
  },
];
const speeds: { field: SpeedField; label: string }[] = [
  { field: "downloadLimitKBs", label: "Download limit" },
  { field: "uploadLimitKBs", label: "Upload limit" },
];

/** A goal in the unit its box shows (seeding time in hours). */
const shown = (field: GoalField, v: number) =>
  field === "seedingMinutes" ? Math.round((v / 60) * 100) / 100 : v;
const stored = (field: GoalField, v: number) =>
  field === "seedingMinutes" ? Math.round(v * 60) : field === "ratio" ? v : Math.round(v);

/** A goal in words: "2", "168 h", "30 min", "no goal". */
function goalWords(field: GoalField, v: number | null): string {
  if (v == null || v < 0) return "no goal";
  if (field === "seedingMinutes") return `${shown(field, v)} h`;
  if (field === "inactiveMinutes") return `${v} min`;
  return String(v);
}

/** KB/s as the speed boxes show it, MB/s like Settings → Speed. */
const mbText = (kbs: number) => (kbs ? String(Math.round((kbs / 1024) * 10) / 10) : "");
const speedWords = (kbs: number) => (kbs ? `${mbText(kbs)} MB/s` : "no limit");

/** The form's state: each goal's choice and text, each speed's text. */
type FormState = {
  modes: Record<GoalField, "follow" | "none" | "own">;
  texts: Record<GoalField | SpeedField, string>;
};

function initialState(own: Record<GoalField, Goal> & Record<SpeedField, number>): FormState {
  const mode = (g: Goal) => (g == null ? "follow" : g < 0 ? "none" : "own");
  return {
    modes: {
      ratio: mode(own.ratio),
      seedingMinutes: mode(own.seedingMinutes),
      inactiveMinutes: mode(own.inactiveMinutes),
    },
    texts: {
      ratio: own.ratio != null && own.ratio >= 0 ? String(own.ratio) : "",
      seedingMinutes:
        own.seedingMinutes != null && own.seedingMinutes >= 0
          ? String(shown("seedingMinutes", own.seedingMinutes))
          : "",
      inactiveMinutes:
        own.inactiveMinutes != null && own.inactiveMinutes >= 0 ? String(own.inactiveMinutes) : "",
      downloadLimitKBs: mbText(own.downloadLimitKBs),
      uploadLimitKBs: mbText(own.uploadLimitKBs),
    },
  };
}

/** The values the form holds, or the fields that aren't numbers. */
function valuesOf(s: FormState): {
  values: Record<GoalField, Goal> & Record<SpeedField, number>;
  bad: Partial<Record<GoalField | SpeedField, string>>;
} {
  const bad: Partial<Record<GoalField | SpeedField, string>> = {};
  const num = (t: string) => Number(t.trim().replace(",", "."));
  const values = {} as Record<GoalField, Goal> & Record<SpeedField, number>;
  for (const { field } of goals) {
    const m = s.modes[field];
    if (m === "follow") values[field] = null;
    else if (m === "none") values[field] = -1;
    else {
      const v = num(s.texts[field]);
      if (s.texts[field].trim() === "" || !Number.isFinite(v) || v < 0)
        bad[field] = "Enter a number.";
      else values[field] = stored(field, v);
    }
  }
  for (const { field } of speeds) {
    const t = s.texts[field].trim();
    const v = t === "" ? 0 : num(t);
    if (!Number.isFinite(v) || v < 0) bad[field] = "Enter a speed, or leave it empty.";
    else values[field] = Math.round(v * 1024);
  }
  return { values, bad };
}

/** The fields, for a torrent or a category. */
function LimitsFields({
  idPrefix,
  state,
  setState,
  inherited,
  followWord,
  noneWord,
  errors,
}: {
  idPrefix: string;
  state: FormState;
  setState: (s: FormState) => void;
  inherited: Record<GoalField | SpeedField, Inherited>;
  /** "As the category" / "As Settings → Seeding". */
  followWord: (from: string) => string;
  /** "No goal for this torrent". */
  noneWord: string;
  errors: Partial<Record<string, string>>;
}) {
  return (
    <div className="flex flex-col gap-3.5">
      <p className="m-0 text-xs font-semibold text-fg-2">Seed goals</p>
      {goals.map(({ field, label, unit, help }) => {
        const id = `${idPrefix}-${field}`;
        const err = errors[field];
        const inh = inherited[field];
        return (
          <div key={field}>
            <label htmlFor={`${id}-mode`} className="mb-1.5 block text-[13px] font-[550]">
              {label}
            </label>
            <div className="flex flex-wrap items-center gap-2">
              <div className="min-w-[220px] flex-1">
                <Select
                  value={state.modes[field]}
                  onValueChange={(m) =>
                    setState({ ...state, modes: { ...state.modes, [field]: m as "follow" } })
                  }
                >
                  <SelectTrigger id={`${id}-mode`} aria-describedby={`${id}-help`}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="follow">
                      {`${followWord(inh.from)}: ${goalWords(field, inh.value)}`}
                    </SelectItem>
                    <SelectItem value="none">{noneWord}</SelectItem>
                    <SelectItem value="own">Its own</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              {state.modes[field] === "own" && (
                <span className="flex items-center gap-2">
                  <Input
                    id={id}
                    aria-label={`${label}, its own`}
                    inputMode="decimal"
                    value={state.texts[field]}
                    onChange={(e) =>
                      setState({ ...state, texts: { ...state.texts, [field]: e.target.value } })
                    }
                    aria-invalid={!!err}
                    aria-describedby={err ? `${id}-error` : undefined}
                    className="w-24 text-right tabular-nums"
                    autoFocus
                  />
                  {unit && <span className="w-10 text-fg-2">{unit}</span>}
                </span>
              )}
            </div>
            {err ? (
              <p id={`${id}-error`} role="alert" className="mt-[5px] mb-0 text-xs text-bad">
                {err}
              </p>
            ) : (
              <p id={`${id}-help`} className="mt-[5px] mb-0 text-xs text-fg-3">
                {help}
              </p>
            )}
          </div>
        );
      })}
      <p className="m-0 mt-1 text-xs font-semibold text-fg-2">Speed</p>
      <div className="flex flex-wrap gap-4">
        {speeds.map(({ field, label }) => {
          const id = `${idPrefix}-${field}`;
          const err = errors[field];
          const inh = inherited[field];
          return (
            <div key={field} className="min-w-[180px] flex-1">
              <label htmlFor={id} className="mb-1.5 block text-[13px] font-[550]">
                {label}
              </label>
              <span className="flex items-center gap-2">
                <Input
                  id={id}
                  inputMode="decimal"
                  value={state.texts[field]}
                  placeholder={
                    inh.value ? `${followWord(inh.from)}: ${speedWords(inh.value)}` : "No limit"
                  }
                  onChange={(e) =>
                    setState({ ...state, texts: { ...state.texts, [field]: e.target.value } })
                  }
                  aria-invalid={!!err}
                  aria-describedby={err ? `${id}-error` : undefined}
                  className="tabular-nums"
                />
                <span className="w-10 text-fg-2">MB/s</span>
              </span>
              {err && (
                <p id={`${id}-error`} role="alert" className="mt-[5px] mb-0 text-xs text-bad">
                  {err}
                </p>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}

/** What a torrent in category gets when a field follows: the category's, else Settings → Seeding's. */
function inheritedFor(
  category: Category | undefined,
  seeding: components["schemas"]["SeedingSettings"] | undefined,
): Record<GoalField | SpeedField, Inherited> {
  const goal = (field: GoalField): Inherited => {
    const c = category?.[field];
    if (category && c != null) return { value: c < 0 ? null : c, from: "category" };
    return { value: seeding?.[field] ?? null, from: "seeding" };
  };
  return {
    ratio: goal("ratio"),
    seedingMinutes: goal("seedingMinutes"),
    inactiveMinutes: goal("inactiveMinutes"),
    downloadLimitKBs: { value: category?.downloadLimitKBs ?? 0, from: "category" },
    uploadLimitKBs: { value: category?.uploadLimitKBs ?? 0, from: "category" },
  };
}

const allFields = [...goals.map((g) => g.field), ...speeds.map((s) => s.field)];

/** Limits… for torrents. Only what's changed is saved, for every one of them. */
export function LimitsDialog({ torrents, onClose }: { torrents: Torrent[]; onClose: () => void }) {
  const first = torrents[0];
  const { data: limits } = useQuery({ ...limitsQuery(first?.hash ?? ""), enabled: !!first });
  const { data: downloads } = useQuery(downloadsQuery);
  const { data: seeding } = useQuery(seedingQuery);
  if (!first) return null;
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent width={560}>
        <DialogHeader
          title={torrents.length === 1 ? "Limits" : `Limits for ${torrents.length} torrents`}
          description={
            torrents.length === 1
              ? first.name
              : "Shown as the first one has them. Only what you change is saved, for all of them."
          }
        />
        {limits && downloads && seeding ? (
          <TorrentLimitsForm
            torrents={torrents}
            own={limits.own}
            inherited={inheritedFor(
              downloads.categories.find((c) => c.name === limits.category),
              seeding,
            )}
            category={limits.category}
            onClose={onClose}
          />
        ) : (
          <DialogBody>
            <Spinner />
          </DialogBody>
        )}
      </DialogContent>
    </Dialog>
  );
}

function TorrentLimitsForm({
  torrents,
  own,
  inherited,
  category,
  onClose,
}: {
  torrents: Torrent[];
  own: components["schemas"]["OwnLimits"];
  inherited: Record<GoalField | SpeedField, Inherited>;
  category: string;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const [start] = useState(() => initialState(own));
  const [state, setState] = useState(start);
  const [errors, setErrors] = useState<Partial<Record<string, string>>>({});
  const save = useMutation({
    mutationFn: (body: components["schemas"]["TorrentsLimits"]) =>
      unwrap(api.PUT("/torrents/limits", { body })),
    onSuccess: () => {
      for (const t of torrents) qc.invalidateQueries({ queryKey: ["torrent", t.hash, "limits"] });
      toast.success(
        torrents.length === 1 ? "Limits saved" : `Limits saved for ${torrents.length} torrents`,
      );
      onClose();
    },
    onError: (err) => {
      if (err instanceof RequestError && Object.keys(err.fields).length) setErrors(err.fields);
      else toast.error(errorText(err));
    },
  });
  const follow = (from: string) =>
    from === "category" && category ? `As the category ${category}` : "As Settings → Seeding";
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        const { values, bad } = valuesOf(state);
        setErrors(bad);
        if (Object.keys(bad).length) return;
        const was = valuesOf(start).values;
        const body: components["schemas"]["TorrentsLimits"] = {
          hashes: torrents.map((t) => t.hash),
        };
        for (const f of allFields) {
          if (values[f] !== was[f]) Object.assign(body, { [f]: values[f] });
        }
        if (Object.keys(body).length === 1) return onClose();
        save.mutate(body);
      }}
    >
      <DialogBody>
        <LimitsFields
          idPrefix="limits"
          state={state}
          setState={setState}
          inherited={inherited}
          followWord={follow}
          noneWord="No goal for this torrent"
          errors={errors}
        />
        <p className="m-0 text-xs text-fg-3">
          At a goal it stops and stays in the list. Apps like Radarr set their own goals when they
          add a torrent.
        </p>
      </DialogBody>
      <DialogFooter>
        <span className="flex-1" />
        <DialogClose asChild>
          <Button type="button">Cancel</Button>
        </DialogClose>
        <Button type="submit" variant="primary" disabled={save.isPending}>
          Save
        </Button>
      </DialogFooter>
    </form>
  );
}

/** Limits… for a category (Settings → Downloads): saved with the category. */
export function CategoryLimitsDialog({ name, onClose }: { name: string; onClose: () => void }) {
  const { data: downloads } = useQuery(downloadsQuery);
  const { data: seeding } = useQuery(seedingQuery);
  const category = downloads?.categories.find((c) => c.name === name);
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent width={560}>
        <DialogHeader
          title={`Limits for ${name}`}
          description="For every torrent in this category, unless a torrent has its own."
        />
        {downloads && seeding && category ? (
          <CategoryLimitsForm
            category={category}
            downloads={downloads}
            inherited={inheritedFor(undefined, seeding)}
            onClose={onClose}
          />
        ) : (
          <DialogBody>
            <Spinner />
          </DialogBody>
        )}
      </DialogContent>
    </Dialog>
  );
}

function CategoryLimitsForm({
  category,
  downloads,
  inherited,
  onClose,
}: {
  category: Category;
  downloads: components["schemas"]["DownloadsSettings"];
  inherited: Record<GoalField | SpeedField, Inherited>;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const [state, setState] = useState(() =>
    initialState({
      ratio: category.ratio,
      seedingMinutes: category.seedingMinutes,
      inactiveMinutes: category.inactiveMinutes,
      downloadLimitKBs: category.downloadLimitKBs ?? 0,
      uploadLimitKBs: category.uploadLimitKBs ?? 0,
    }),
  );
  const [errors, setErrors] = useState<Partial<Record<string, string>>>({});
  const index = downloads.categories.findIndex((c) => c.name === category.name);
  const save = useMutation({
    mutationFn: (next: Category[]) =>
      unwrap(api.PUT("/settings/downloads", { body: { ...downloads, categories: next } })),
    onSuccess: (saved) => {
      qc.setQueryData(downloadsQuery.queryKey, saved);
      toast.success(`Limits saved for ${category.name}`);
      onClose();
    },
    onError: (err) => {
      if (err instanceof RequestError) {
        const prefix = `categories.${index}.`;
        const mine = Object.fromEntries(
          Object.entries(err.fields)
            .filter(([k]) => k.startsWith(prefix))
            .map(([k, v]) => [k.slice(prefix.length), v]),
        );
        if (Object.keys(mine).length) return setErrors(mine);
      }
      toast.error(errorText(err));
    },
  });
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        const { values, bad } = valuesOf(state);
        setErrors(bad);
        if (Object.keys(bad).length) return;
        // Unset goals are left out: the category follows Settings → Seeding.
        const next: Category = { name: category.name, folder: category.folder };
        for (const { field } of goals) {
          const v = values[field];
          if (v != null) next[field] = v;
        }
        if (values.downloadLimitKBs) next.downloadLimitKBs = values.downloadLimitKBs;
        if (values.uploadLimitKBs) next.uploadLimitKBs = values.uploadLimitKBs;
        save.mutate(downloads.categories.map((c) => (c.name === category.name ? next : c)));
      }}
    >
      <DialogBody>
        <LimitsFields
          idPrefix="category-limits"
          state={state}
          setState={setState}
          inherited={inherited}
          followWord={() => "As Settings → Seeding"}
          noneWord="No goal for this category"
          errors={errors}
        />
        <p className="m-0 text-xs text-fg-3">
          A speed limit here applies to each of its torrents on its own, within Settings → Speed.
        </p>
      </DialogBody>
      <DialogFooter>
        <span className="flex-1" />
        <DialogClose asChild>
          <Button type="button">Cancel</Button>
        </DialogClose>
        <Button type="submit" variant="primary" disabled={save.isPending}>
          Save
        </Button>
      </DialogFooter>
    </form>
  );
}
