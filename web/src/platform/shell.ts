/**
 * What the desktop app does for the page that a browser can't: the three
 * commands umbra-desktop allows (its src-tauri/src/files.rs), and the paths
 * of dropped files. Reached through `platform().shell`, which a browser
 * doesn't have. Tauri's package is loaded on the first call, so the page a
 * browser gets doesn't carry it.
 */
export type Shell = {
  /** The system's window for choosing a file or folder: its full path, or undefined if cancelled. */
  pick(what: "file" | "folder", start?: string): Promise<string | undefined>;
  /** Opens the file manager with this selected. */
  showInFolder(path: string): Promise<void>;
  /**
   * Asks where to save, then saves: one file under a name the person can
   * change, several into a folder. Answers where, or undefined if cancelled.
   */
  save(files: { name: string; blob: Blob }[]): Promise<string | undefined>;
};

/** What went wrong in the shell, in its own words, ready to show. */
export class ShellError extends Error {}

async function call<T>(command: string, args: Record<string, unknown>): Promise<T> {
  const { invoke } = await import("@tauri-apps/api/core");
  try {
    return await invoke<T>(command, args);
  } catch (err) {
    throw new ShellError(typeof err === "string" ? err : "The app couldn't do that.");
  }
}

function base64(blob: Blob): Promise<string> {
  return new Promise((ok, fail) => {
    const r = new FileReader();
    // "data:…;base64,xxxx"; an empty file has nothing after the comma.
    r.onload = () => ok(String(r.result).split(",")[1] ?? "");
    r.onerror = () => fail(new ShellError("Couldn't read the file to save."));
    r.readAsDataURL(blob);
  });
}

export const tauriShell: Shell = {
  pick: async (what, start) =>
    (await call<string | null>("pick", { folder: what === "folder", start: start || null })) ??
    undefined,
  showInFolder: (path) => call("show_in_folder", { path }),
  save: async (files) => {
    const encoded = await Promise.all(
      files.map(async (f) => ({ name: f.name, base64: await base64(f.blob) })),
    );
    return (await call<string | null>("save_files", { files: encoded })) ?? undefined;
  },
};

/**
 * The full paths of what was dropped, where the app knows them (Linux: its
 * drops.js puts them on the event). Empty anywhere else.
 */
export function droppedPaths(e: { nativeEvent: Event }): string[] {
  const paths = (e.nativeEvent as Event & { umbraPaths?: unknown }).umbraPaths;
  return Array.isArray(paths) ? paths.filter((p): p is string => typeof p === "string") : [];
}
