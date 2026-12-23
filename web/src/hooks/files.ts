import { toast } from "sonner";
import { type ApiError, api, RequestError, unwrap } from "@/api/client";
import { platform } from "@/platform";
import { ShellError } from "@/platform/shell";
import { errorText } from "./torrents";

/** The desktop app's file features (platform/shell.ts), with their messages. */

const problem = (err: unknown) => (err instanceof ShellError ? err.message : errorText(err));

/** "Show in folder": a torrent, or one file of it by its number. */
export async function showInFolder(hash: string, file?: number) {
  try {
    const { path } = await unwrap(
      api.GET("/torrents/{hash}/location", { params: { path: { hash }, query: { file } } }),
    );
    await platform().shell?.showInFolder(path);
  } catch (err) {
    toast.error(problem(err));
  }
}

/** Asks for a file or folder; undefined if cancelled (or it failed, which is said). */
export async function choosePath(what: "file" | "folder", start?: string) {
  try {
    return await platform().shell?.pick(what, start);
  } catch (err) {
    toast.error(problem(err));
    return undefined;
  }
}

/** The name the server offers a file under, from Content-Disposition. */
export function offeredName(res: Response, otherwise: string): string {
  const header = res.headers.get("Content-Disposition") ?? "";
  const encoded = /filename\*=utf-8''([^;]+)/i.exec(header)?.[1];
  if (encoded) {
    try {
      return decodeURIComponent(encoded);
    } catch {}
  }
  const m = /filename=(?:"((?:[^"\\]|\\.)*)"|([^;\s]+))/i.exec(header);
  return m?.[1]?.replace(/\\(.)/g, "$1") ?? m?.[2] ?? otherwise;
}

/**
 * Fetches small files the server makes and has the app save them where the
 * person chooses. A browser downloads the same addresses itself.
 */
export async function saveFrom(hrefs: string[], otherwise: string) {
  try {
    const files = [];
    for (const href of hrefs) {
      const res = await fetch(href, { credentials: "same-origin" });
      if (!res.ok)
        throw new RequestError(
          res.status,
          (await res.json().catch(() => undefined)) as ApiError | undefined,
        );
      files.push({ name: offeredName(res, otherwise), blob: await res.blob() });
    }
    const where = await platform().shell?.save(files);
    if (where) toast.success(`Saved to ${where}`);
  } catch (err) {
    toast.error(problem(err));
  }
}
