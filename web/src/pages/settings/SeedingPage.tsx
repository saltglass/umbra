import { api, unwrap } from "@/api/client";
import type { components } from "@/api/schema";
import {
  NumberBox,
  Row,
  SaveStatus,
  Section,
  SettingsPage,
  useIds,
  useSettingsGroup,
} from "@/components/settings/parts";

type Seeding = components["schemas"]["SeedingSettings"];

/** NumberBox's value for an empty box, which means no goal (null). */
const off = -1;

/**
 * Settings → Seeding (M4): when a finished torrent has seeded enough. Not
 * drawn in the design; built in the style of Queue. A category's goals, or
 * a torrent's own, come first. At a goal a torrent is stopped, never
 * removed (Dan, 2026-10-30).
 */
export function SeedingPage() {
  const id = useIds("ratio", "seeding", "inactive");
  const g = useSettingsGroup<Seeding>(
    ["settings", "seeding"],
    () => unwrap(api.GET("/settings/seeding")),
    (v) => unwrap(api.PUT("/settings/seeding", { body: v })),
  );
  const s = g.data;
  const hours = s?.seedingMinutes == null ? undefined : s.seedingMinutes / 60;
  return (
    <SettingsPage
      title="Seeding"
      lead="When a finished torrent has shared enough. Leave a goal empty to have none; torrents with no goal seed until you, or an app, stop them."
    >
      <Section
        title="Goals"
        description="The first goal reached counts. A category's goals, or a torrent's own (Radarr and Sonarr send theirs), come before these. At a goal a torrent stops and stays in the list until you, or the app that added it, remove it. Starting it again lets it seed on."
      >
        <Row
          label="Seed ratio"
          help="Uploaded divided by downloaded. 1 means it has shared as much as it took."
          htmlFor={id.ratio}
          error={g.errors.ratio}
        >
          <NumberBox
            id={id.ratio}
            value={s?.ratio ?? undefined}
            empty={off}
            step="0.1"
            unit=" "
            placeholder="No goal"
            onCommit={(v) => g.save({ ratio: v === off ? null : v })}
            invalid={!!g.errors.ratio}
          />
        </Row>
        <Row
          label="Seeding time"
          help="How long it has seeded in all. A week is 168 hours."
          htmlFor={id.seeding}
          error={g.errors.seedingMinutes}
        >
          <NumberBox
            id={id.seeding}
            value={hours}
            empty={off}
            step="0.5"
            unit="hours"
            placeholder="No goal"
            onCommit={(v) => g.save({ seedingMinutes: v === off ? null : Math.round(v * 60) })}
            invalid={!!g.errors.seedingMinutes}
          />
        </Row>
        <Row
          label="Inactive for"
          help="Seeding with nothing uploaded for this long: nobody wants it any more."
          htmlFor={id.inactive}
          error={g.errors.inactiveMinutes}
        >
          <NumberBox
            id={id.inactive}
            value={s?.inactiveMinutes ?? undefined}
            empty={off}
            unit="min"
            placeholder="No goal"
            onCommit={(v) => g.save({ inactiveMinutes: v === off ? null : Math.round(v) })}
            invalid={!!g.errors.inactiveMinutes}
          />
        </Row>
      </Section>
      <SaveStatus status={g.status} error={g.errors[""]} />
    </SettingsPage>
  );
}
