import { FolderOpen } from "lucide-react";
import { Button } from "@/components/ui/button";
import { choosePath } from "@/hooks/files";
import { platform } from "@/platform";

/** "Browse" beside a box for a folder, in the desktop app; nothing in a browser. */
export function Browse({
  label,
  start,
  onPick,
}: {
  /** What it's for, read out: "Choose the download folder". */
  label: string;
  /** The folder to open at. */
  start?: string;
  onPick: (folder: string) => void;
}) {
  if (!platform().shell) return null;
  return (
    <Button
      type="button"
      className="flex-none"
      aria-label={label}
      onClick={async () => {
        const folder = await choosePath("folder", start);
        if (folder) onPick(folder);
      }}
    >
      <FolderOpen aria-hidden="true" />
      Browse
    </Button>
  );
}
