import { Gauge, Plus, Trash2 } from "lucide-react";
import { useState } from "react";
import { api, unwrap } from "@/api/client";
import type { components } from "@/api/schema";
import { CategoryLimitsDialog } from "@/components/dialogs/LimitsDialog";
import { Browse } from "@/components/settings/Browse";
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
import { downloadsQuery } from "@/components/shell/Toolbar";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { platform } from "@/platform";

type Downloads = components["schemas"]["DownloadsSettings"];
type Queue = components["schemas"]["QueueSettings"];
type Connection = components["schemas"]["ConnectionSettings"];

/** Settings → Downloads: folders, categories, and the space kept free. */
export function DownloadsPage() {
  const id = useIds("folder", "incomplete", "watch", "low", "newName", "newFolder");
  const g = useSettingsGroup<Downloads>(
    downloadsQuery.queryKey,
    () => unwrap(api.GET("/settings/downloads")),
    (v) => unwrap(api.PUT("/settings/downloads", { body: v })),
  );
  const d = g.data;
  const [newName, setNewName] = useState("");
  const [newFolder, setNewFolder] = useState("");
  const [limitsFor, setLimitsFor] = useState<string>();
  const cats = d?.categories ?? [];
  const setCats = (categories: Downloads["categories"]) => g.save({ categories });
  return (
    <SettingsPage
      title="Downloads"
      lead="Where torrents are saved, and the categories that sort them."
    >
      <Section
        title="Folders"
        description={
          platform().shell
            ? "Folders on this computer."
            : "Full paths on the server running Umbra (in Docker, as mounted in the container)."
        }
      >
        <Row
          label="Download folder"
          help="Where torrents are saved unless their category says otherwise."
          htmlFor={id.folder}
          error={g.errors.folder}
          wide
        >
          <TextBox
            id={id.folder}
            value={d?.folder ?? ""}
            placeholder={d?.defaultFolder}
            mono
            onCommit={(v) => g.save({ folder: v })}
            invalid={!!g.errors.folder}
          />
          <Browse
            label="Choose the download folder"
            start={d?.folder || d?.defaultFolder}
            onPick={(v) => g.save({ folder: v })}
          />
        </Row>
        <Row
          label="Keep unfinished downloads in"
          help="Optional. Downloads stay here until they finish, then move to their folder. Leave empty to download straight into the folder."
          htmlFor={id.incomplete}
          error={g.errors.incompleteFolder}
          wide
        >
          <TextBox
            id={id.incomplete}
            value={d?.incompleteFolder ?? ""}
            placeholder="Off"
            mono
            onCommit={(v) => g.save({ incompleteFolder: v })}
            invalid={!!g.errors.incompleteFolder}
          />
          <Browse
            label="Choose the folder for unfinished downloads"
            start={d?.incompleteFolder || d?.folder || d?.defaultFolder}
            onPick={(v) => g.save({ incompleteFolder: v })}
          />
        </Row>
        <Row
          label="Watch folder"
          help="Optional. .torrent and .magnet files put here are added and started; in a subfolder named after a category, with that category. Each is then renamed to end in .added, or .failed if it couldn't be added (the Logs page says why)."
          htmlFor={id.watch}
          error={g.errors.watchFolder}
          wide
        >
          <TextBox
            id={id.watch}
            value={d?.watchFolder ?? ""}
            placeholder="Off"
            mono
            onCommit={(v) => g.save({ watchFolder: v })}
            invalid={!!g.errors.watchFolder}
          />
          <Browse
            label="Choose the watch folder"
            start={d?.watchFolder || d?.folder || d?.defaultFolder}
            onPick={(v) => g.save({ watchFolder: v })}
          />
        </Row>
        <Row
          label="Keep this much disk space free"
          help="Below this, a banner warns you, and downloads that would go below it wait until there's room (each download folder's disk is checked). 0 turns both off."
          htmlFor={id.low}
          error={g.errors.lowSpaceWarningGB}
        >
          <NumberBox
            id={id.low}
            value={d?.lowSpaceWarningGB}
            unit="GB"
            onCommit={(v) => g.save({ lowSpaceWarningGB: Math.round(v) })}
            invalid={!!g.errors.lowSpaceWarningGB}
          />
        </Row>
      </Section>

      <Section
        title="Categories"
        description="Each category saves to its own folder. Changing a torrent's category doesn't move its files; use Move to… for that."
      >
        {cats.map((c, i) => {
          const err = g.errors[`categories.${i}.name`] || g.errors[`categories.${i}.folder`];
          return (
            <div key={c.name} className="border-t border-border px-[18px] py-2.5">
              <div className="flex flex-wrap items-center gap-2">
                <span className="w-32 truncate font-[550]" title={c.name}>
                  {c.name}
                </span>
                <div className="min-w-[200px] flex-1">
                  <TextBox
                    id={`${id.folder}-cat-${i}`}
                    value={c.folder}
                    placeholder={`The download folder`}
                    mono
                    onCommit={(v) =>
                      setCats(cats.map((x, j) => (j === i ? { ...x, folder: v } : x)))
                    }
                    invalid={!!err}
                  />
                </div>
                <Browse
                  label={`Choose the folder for ${c.name}`}
                  start={c.folder || d?.folder || d?.defaultFolder}
                  onPick={(v) => setCats(cats.map((x, j) => (j === i ? { ...x, folder: v } : x)))}
                />
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={`Limits for ${c.name}`}
                  title="Limits"
                  onClick={() => setLimitsFor(c.name)}
                >
                  <Gauge aria-hidden="true" />
                </Button>
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={`Remove category ${c.name}`}
                  onClick={() => setCats(cats.filter((_, j) => j !== i))}
                >
                  <Trash2 aria-hidden="true" />
                </Button>
              </div>
              {categoryLimits(c) && (
                <p className="mt-1 mb-0 text-xs text-fg-3">Limits: {categoryLimits(c)}</p>
              )}
              {err && (
                <p role="alert" className="mt-1 mb-0 text-[12.5px] text-bad">
                  {err}
                </p>
              )}
            </div>
          );
        })}
        <form
          className="flex flex-wrap items-center gap-2 border-t border-border px-[18px] py-2.5"
          onSubmit={(e) => {
            e.preventDefault();
            if (!newName.trim()) return;
            setCats([...cats, { name: newName.trim(), folder: newFolder.trim() }]);
            setNewName("");
            setNewFolder("");
          }}
        >
          <label htmlFor={id.newName} className="sr-only">
            New category's name
          </label>
          <Input
            id={id.newName}
            value={newName}
            onChange={(e) => setNewName(e.target.value)}
            placeholder="New category"
            className="w-32"
          />
          <label htmlFor={id.newFolder} className="sr-only">
            New category's folder
          </label>
          <Input
            id={id.newFolder}
            value={newFolder}
            onChange={(e) => setNewFolder(e.target.value)}
            placeholder="Its folder (empty: the download folder)"
            className="min-w-[200px] flex-1 font-mono text-xs"
          />
          <Browse
            label="Choose the new category's folder"
            start={d?.folder || d?.defaultFolder}
            onPick={setNewFolder}
          />
          <Button type="submit" disabled={!newName.trim()}>
            <Plus aria-hidden="true" />
            Add
          </Button>
        </form>
      </Section>
      <SaveStatus status={g.status} error={g.errors[""] || g.errors.categories} />
      {limitsFor && (
        <CategoryLimitsDialog name={limitsFor} onClose={() => setLimitsFor(undefined)} />
      )}
    </SettingsPage>
  );
}

/** A category's own limits in a few words ("ratio 2 · 168 h seeding · ↑ 0.3 MB/s"), or "". */
function categoryLimits(c: Downloads["categories"][number]): string {
  const mb = (kb: number) => `${Math.round((kb / 1024) * 10) / 10} MB/s`;
  const words: string[] = [];
  if (c.ratio != null) words.push(c.ratio < 0 ? "no ratio goal" : `ratio ${c.ratio}`);
  if (c.seedingMinutes != null)
    words.push(
      c.seedingMinutes < 0
        ? "no seeding-time goal"
        : `${Math.round((c.seedingMinutes / 60) * 100) / 100} h seeding`,
    );
  if (c.inactiveMinutes != null)
    words.push(c.inactiveMinutes < 0 ? "no inactive goal" : `inactive ${c.inactiveMinutes} min`);
  if (c.downloadLimitKBs) words.push(`↓ ${mb(c.downloadLimitKBs)}`);
  if (c.uploadLimitKBs) words.push(`↑ ${mb(c.uploadLimitKBs)}`);
  return words.join(" · ");
}

/** Settings → Queue: how many run at once. */
export function QueuePage() {
  const id = useIds("downloads", "seeds");
  const g = useSettingsGroup<Queue>(
    ["settings", "queue"],
    () => unwrap(api.GET("/settings/queue")),
    (v) => unwrap(api.PUT("/settings/queue", { body: v })),
  );
  return (
    <SettingsPage
      title="Queue"
      lead="How many torrents run at once. The rest wait their turn, in queue order."
    >
      <Section title="Active torrents">
        <Row
          label="Downloads at once"
          help="Unfinished torrents downloading together. Force-started ones don't count."
          htmlFor={id.downloads}
          error={g.errors.maxActiveDownloads}
        >
          <NumberBox
            id={id.downloads}
            value={g.data?.maxActiveDownloads}
            onCommit={(v) => g.save({ maxActiveDownloads: Math.round(v) })}
            invalid={!!g.errors.maxActiveDownloads}
          />
        </Row>
        <Row
          label="Seeds at once"
          help="Finished torrents uploading together. Leave empty for no limit."
          htmlFor={id.seeds}
          error={g.errors.maxActiveSeeds}
        >
          <NumberBox
            id={id.seeds}
            value={g.data?.maxActiveSeeds}
            placeholder="No limit"
            onCommit={(v) => g.save({ maxActiveSeeds: Math.round(v) })}
            invalid={!!g.errors.maxActiveSeeds}
          />
        </Row>
      </Section>
      <SaveStatus status={g.status} error={g.errors[""]} />
    </SettingsPage>
  );
}

/** Settings → Connection: the peer port, and the DHT and peer exchange. */
export function ConnectionPage() {
  const id = useIds("port", "dht", "pex");
  const g = useSettingsGroup<Connection>(
    ["settings", "connection"],
    () => unwrap(api.GET("/settings/connection")),
    (v) => unwrap(api.PUT("/settings/connection", { body: v })),
  );
  const c = g.data;
  return (
    <SettingsPage
      title="Connection"
      lead="How peers find and reach Umbra. Umbra never opens a port on your router."
    >
      <Section title="Peers">
        <Row
          label="Peer port"
          help="The port other peers connect to, TCP and UDP, without a VPN. Behind a VPN, peers use the port it forwards (Settings → VPN)."
          htmlFor={id.port}
          error={g.errors.listenPort}
        >
          <NumberBox
            id={id.port}
            value={c?.listenPort}
            onCommit={(v) => g.save({ listenPort: Math.round(v) })}
            invalid={!!g.errors.listenPort}
          />
        </Row>
        <Row
          label="DHT"
          help="Find peers without a tracker. Private torrents never use it."
          htmlFor={id.dht}
        >
          <Switch
            id={id.dht}
            checked={c?.dht ?? false}
            disabled={!c}
            onCheckedChange={(on) => g.save({ dht: on })}
          />
        </Row>
        <Row
          label="Peer exchange"
          help="Learn about more peers from the ones connected. Private torrents never use it."
          htmlFor={id.pex}
        >
          <Switch
            id={id.pex}
            checked={c?.pex ?? false}
            disabled={!c}
            onCheckedChange={(on) => g.save({ pex: on })}
          />
        </Row>
      </Section>
      <SaveStatus status={g.status} error={g.errors[""]} />
    </SettingsPage>
  );
}
