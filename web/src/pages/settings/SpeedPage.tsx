import { CalendarClock, Turtle } from "lucide-react";
import { api, unwrap } from "@/api/client";
import type { components } from "@/api/schema";
import {
  NumberBox,
  Row,
  SaveStatus,
  Section,
  SettingsPage,
  TextBox,
  useIds,
  useSettingsGroup,
} from "@/components/settings/parts";
import { Notice } from "@/components/ui/notice";
import { Switch } from "@/components/ui/switch";
import { speedQuery } from "@/hooks/torrents";
import { cn } from "@/lib/utils";

type Speed = components["schemas"]["SpeedSettings"];

/** Limits are kept in KB/s; the page shows MB/s (1024 KB), as the popover does. */
const mb = (kb: number) => (kb ? Math.round((kb / 1024) * 10) / 10 : 0);
const kb = (mbs: number) => Math.round(mbs * 1024);

const days = [
  { n: 1, short: "Mon", long: "Monday" },
  { n: 2, short: "Tue", long: "Tuesday" },
  { n: 3, short: "Wed", long: "Wednesday" },
  { n: 4, short: "Thu", long: "Thursday" },
  { n: 5, short: "Fri", long: "Friday" },
  { n: 6, short: "Sat", long: "Saturday" },
  { n: 0, short: "Sun", long: "Sunday" },
];

/** "Monday to Friday", "Saturday and Sunday", "Monday, Wednesday and Friday". */
export function dayWords(chosen: number[]): string {
  const order = days.filter((d) => chosen.includes(d.n));
  if (order.length === 7) return "every day";
  const idx = order.map((d) => days.indexOf(d));
  const run = idx.length > 2 && idx.every((v, i) => i === 0 || v === (idx[i - 1] as number) + 1);
  if (run) return `${order[0]?.long} to ${order.at(-1)?.long}`;
  const names = order.map((d) => d.long);
  return names.length > 1
    ? `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`
    : (names[0] ?? "no days");
}

export function SpeedPage() {
  const id = useIds("down", "up", "slowDown", "slowUp", "sched", "from", "to");
  const g = useSettingsGroup<Speed>(
    speedQuery.queryKey,
    () => unwrap(api.GET("/settings/speed")),
    (v) => unwrap(api.PUT("/settings/speed", { body: v })),
  );
  const s = g.data;
  const sch = s?.slowModeSchedule;
  const setSchedule = (change: Partial<Speed["slowModeSchedule"]>) =>
    sch && g.save({ slowModeSchedule: { ...sch, ...change } });
  return (
    <SettingsPage
      title="Speed"
      lead="Keep the connection usable for everything else. Limits apply to all torrents together."
    >
      <Section title="Limits" description="What Umbra may use all the time.">
        <Row
          label="Download limit"
          help="The most Umbra will download at once. Leave empty for no limit."
          htmlFor={id.down}
          error={g.errors.downloadLimitKBs}
        >
          <NumberBox
            id={id.down}
            value={s && mb(s.downloadLimitKBs)}
            placeholder="No limit"
            unit="MB/s"
            onCommit={(v) => g.save({ downloadLimitKBs: kb(v) })}
            invalid={!!g.errors.downloadLimitKBs}
          />
        </Row>
        <Row
          label="Upload limit"
          help="The most Umbra will upload at once. Leave empty for no limit."
          htmlFor={id.up}
          error={g.errors.uploadLimitKBs}
        >
          <NumberBox
            id={id.up}
            value={s && mb(s.uploadLimitKBs)}
            placeholder="No limit"
            unit="MB/s"
            onCommit={(v) => g.save({ uploadLimitKBs: kb(v) })}
            invalid={!!g.errors.uploadLimitKBs}
          />
        </Row>
      </Section>

      <Section
        title={
          <>
            <Turtle className="size-4" aria-hidden="true" />
            Slow mode
          </>
        }
        description="A second, lower pair of limits you can switch to with the turtle in the top bar."
      >
        <Row
          label="Slow-mode download limit"
          help="Used while slow mode is on."
          htmlFor={id.slowDown}
          error={g.errors.slowDownloadKBs}
        >
          <NumberBox
            id={id.slowDown}
            value={s && mb(s.slowDownloadKBs)}
            placeholder="No limit"
            unit="MB/s"
            onCommit={(v) => g.save({ slowDownloadKBs: kb(v) })}
            invalid={!!g.errors.slowDownloadKBs}
          />
        </Row>
        <Row
          label="Slow-mode upload limit"
          help="Used while slow mode is on."
          htmlFor={id.slowUp}
          error={g.errors.slowUploadKBs}
        >
          <NumberBox
            id={id.slowUp}
            value={s && mb(s.slowUploadKBs)}
            placeholder="No limit"
            unit="MB/s"
            onCommit={(v) => g.save({ slowUploadKBs: kb(v) })}
            invalid={!!g.errors.slowUploadKBs}
          />
        </Row>
        <Row
          label="Turn slow mode on a schedule"
          help="Switches it on and off for you, on the days and hours below."
          htmlFor={id.sched}
        >
          <Switch
            id={id.sched}
            checked={sch?.enabled ?? false}
            disabled={!sch}
            onCheckedChange={(on) => setSchedule({ enabled: on })}
          />
        </Row>
        {sch?.enabled && (
          <div className="border-t border-border px-[18px] py-[13px]">
            <div className="mb-3.5 flex flex-wrap items-center gap-1.5">
              <fieldset className="m-0 flex flex-wrap gap-1.5 border-0 p-0">
                <legend className="sr-only">Days</legend>
                {days.map((d) => {
                  const on = sch.days.includes(d.n);
                  return (
                    <button
                      key={d.n}
                      type="button"
                      aria-pressed={on}
                      aria-label={d.long}
                      onClick={() =>
                        setSchedule({
                          days: on ? sch.days.filter((x) => x !== d.n) : [...sch.days, d.n].sort(),
                        })
                      }
                      className={cn(
                        "inline-flex h-[30px] w-[38px] cursor-pointer items-center justify-center rounded-sm border border-border-2 bg-panel-2 text-xs font-[550] text-fg-2",
                        on && "border-accent bg-accent/20 text-fg",
                      )}
                    >
                      {d.short}
                    </button>
                  );
                })}
              </fieldset>
              <span className="flex-1" />
              <label htmlFor={id.from} className="text-fg-2">
                from
              </label>
              <TextBox
                id={id.from}
                value={sch.from}
                onCommit={(v) => setSchedule({ from: v })}
                className="w-[92px] text-center tabular-nums"
                invalid={!!g.errors["slowModeSchedule.from"]}
              />
              <label htmlFor={id.to} className="text-fg-2">
                to
              </label>
              <TextBox
                id={id.to}
                value={sch.to}
                onCommit={(v) => setSchedule({ to: v })}
                className="w-[92px] text-center tabular-nums"
                invalid={!!g.errors["slowModeSchedule.to"]}
              />
            </div>
            {(g.errors["slowModeSchedule.from"] ||
              g.errors["slowModeSchedule.to"] ||
              g.errors["slowModeSchedule.days"]) && (
              <p role="alert" className="mt-0 mb-2 text-[12.5px] text-bad">
                {g.errors["slowModeSchedule.from"] ||
                  g.errors["slowModeSchedule.to"] ||
                  g.errors["slowModeSchedule.days"]}
              </p>
            )}
            <Notice tone="info">
              <CalendarClock className="hidden" aria-hidden="true" />
              <span>
                {sch.days.length === 0 ? (
                  "Choose at least one day."
                ) : (
                  <>
                    Slow mode runs{" "}
                    <b>
                      {dayWords(sch.days)}, {sch.from}–{sch.to}
                    </b>
                    . At all other times Umbra uses the normal limits.
                  </>
                )}
              </span>
            </Notice>
          </div>
        )}
      </Section>
      <SaveStatus status={g.status} error={g.errors[""]} />
    </SettingsPage>
  );
}
