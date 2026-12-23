import { useMutation, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { toast } from "sonner";
import { api, RequestError, unwrap } from "@/api/client";
import { Browse } from "@/components/settings/Browse";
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
import { Field } from "@/components/ui/misc";
import { RadioGroup, RadioOption } from "@/components/ui/radio-group";
import { errorText } from "@/hooks/torrents";
import { bytes } from "@/lib/format";
import { removeWording, type Torrent } from "@/lib/torrents";
import { platform } from "@/platform";

/** "a, b and 1 more." */
function names(ts: Torrent[]): string {
  if (ts.length === 1) return ts[0]?.name ?? "";
  if (ts.length === 2) return `${ts[0]?.name} and ${ts[1]?.name}.`;
  return `${ts[0]?.name}, ${ts[1]?.name} and ${ts.length - 2} more.`;
}

const torrentsWord = (n: number) => (n === 1 ? "torrent" : `${n} torrents`);

/**
 * Remove (the design's Remove dialog): keeping the files is the default;
 * deleting them says how much it frees and that it can't be undone, and
 * that they're the person's original files when a torrent was made from
 * them (removeWording). No Undo afterwards.
 */
export function RemoveDialog({ torrents, onClose }: { torrents: Torrent[]; onClose: () => void }) {
  const [choice, setChoice] = useState("keep");
  const onDisk = torrents.reduce((s, t) => s + t.size * t.progress, 0);
  const words = removeWording(torrents);
  const remove = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/torrents/remove", {
          body: { hashes: torrents.map((t) => t.hash), deleteFiles: choice === "delete" },
        }),
      ),
    onSuccess: () => {
      toast.success(
        choice === "delete"
          ? `Removed ${torrentsWord(torrents.length)} and deleted the files`
          : `Removed ${torrentsWord(torrents.length)}; the files are still on disk`,
      );
      onClose();
    },
    onError: (err) => toast.error(errorText(err)),
  });
  const title = torrents.length === 1 ? "Remove torrent" : `Remove ${torrents.length} torrents`;
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent width={500}>
        <DialogHeader title={title} description={names(torrents)} />
        <DialogBody className="gap-2.5">
          <RadioGroup
            value={choice}
            onValueChange={setChoice}
            aria-label="What happens to the files"
          >
            <RadioOption value="keep" title="Remove torrent" description={words.keep} />
            <RadioOption
              value="delete"
              danger
              title={`Remove and delete files (${bytes(onDisk)})`}
              description={words.delete}
            />
          </RadioGroup>
        </DialogBody>
        <DialogFooter>
          <span className="flex-1" />
          <DialogClose asChild>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            variant={choice === "delete" ? "danger" : "primary"}
            disabled={remove.isPending}
            onClick={() => remove.mutate()}
          >
            {torrents.length === 1 ? "Remove torrent" : `Remove ${torrents.length} torrents`}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/**
 * Move to… (Dan, 2026-10-28): a full path, with the folders Umbra knows
 * (the default, the incomplete folder, each category's) offered; the
 * server checks it as Settings does. No folder browser.
 */
export function MoveDialog({ torrents, onClose }: { torrents: Torrent[]; onClose: () => void }) {
  const { data } = useQuery(downloadsQuery);
  const [folder, setFolder] = useState(torrents.length === 1 ? (torrents[0]?.savePath ?? "") : "");
  const [error, setError] = useState<string>();
  const suggestions = [
    ...new Set(
      [
        data?.folder || data?.defaultFolder,
        data?.incompleteFolder,
        ...(data?.categories ?? []).map((c) => c.folder),
      ].filter((f): f is string => !!f),
    ),
  ];
  const move = useMutation({
    mutationFn: () =>
      unwrap(api.POST("/torrents/move", { body: { hashes: torrents.map((t) => t.hash), folder } })),
    onSuccess: () => {
      toast.success(`Moving ${torrentsWord(torrents.length)} to ${folder}`);
      onClose();
    },
    onError: (err) => {
      if (err instanceof RequestError && err.fields.folder) setError(err.fields.folder);
      else toast.error(errorText(err));
    },
  });
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent width={520}>
        <DialogHeader
          title={torrents.length === 1 ? "Move torrent" : `Move ${torrents.length} torrents`}
          description={names(torrents)}
        />
        <form
          onSubmit={(e) => {
            e.preventDefault();
            setError(undefined);
            move.mutate();
          }}
        >
          <DialogBody>
            <Field
              id="move-folder"
              label="Move the files to"
              error={error}
              help={`${platform().shell ? "" : "A full path on the server. "}Files there already are never overwritten; a finished torrent keeps seeding while it moves.`}
            >
              <div className="flex gap-2">
                <Input
                  id="move-folder"
                  value={folder}
                  onChange={(e) => setFolder(e.target.value)}
                  className="font-mono text-xs"
                  aria-invalid={!!error}
                  aria-describedby={error ? "move-folder-error" : "move-folder-help"}
                  autoFocus
                />
                <Browse label="Choose the folder to move to" start={folder} onPick={setFolder} />
              </div>
            </Field>
            {suggestions.length > 0 && (
              <div className="flex flex-wrap gap-1.5">
                {suggestions.map((s) => (
                  <Button
                    key={s}
                    type="button"
                    className="h-[26px] font-mono text-xs"
                    onClick={() => setFolder(s)}
                  >
                    {s}
                  </Button>
                ))}
              </div>
            )}
          </DialogBody>
          <DialogFooter>
            <span className="flex-1" />
            <DialogClose asChild>
              <Button type="button">Cancel</Button>
            </DialogClose>
            <Button type="submit" variant="primary" disabled={!folder.trim() || move.isPending}>
              Move
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
