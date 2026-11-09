import { useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { api, unwrap } from "@/api/client";
import { bytes } from "@/lib/format";
import { urlBase } from "@/lib/utils";

/**
 * Downloading torrents' files to this computer (M10, docs/m10-plan.md).
 * Each download asks the server first (?check=true): a refusal (moving,
 * missing, turned off) then shows as a toast, where a plain link would
 * leave the page for the server's error. Then the browser downloads it
 * itself, as an attachment, so the page stays.
 */

export const fileDataHref = (hash: string, index: number) =>
  `${urlBase()}/api/v1/torrents/${encodeURIComponent(hash)}/files/${index}/data`;
export const torrentDataHref = (hash: string) =>
  `${urlBase()}/api/v1/torrents/${encodeURIComponent(hash)}/data`;

/** A zip from this size on gets a word about not resuming. */
export const bigZip = 4 * 1024 ** 3;

/** Asks, then downloads: a file or a whole torrent. */
export async function download(href: string) {
  let res: Response;
  try {
    res = await fetch(`${href}?check=true`, { credentials: "same-origin" });
  } catch {
    toast.error("Couldn't reach Umbra to download it.");
    return;
  }
  const body = (await res.json().catch(() => undefined)) as
    | { name?: string; size?: number; zip?: boolean; message?: string }
    | undefined;
  if (!res.ok) {
    toast.error(body?.message ?? `Couldn't download it (${res.status}).`);
    return;
  }
  if (body?.zip && (body.size ?? 0) >= bigZip) {
    toast.info(`Downloading ${body.name} (${bytes(body.size ?? 0)})`, {
      description:
        "A zip can't carry on if the connection drops. For one this big, the Files tab downloads one file at a time, and each can.",
      duration: 12_000,
    });
  }
  const a = document.createElement("a");
  a.href = href;
  a.download = "";
  a.click();
}

/**
 * Whether Settings → Security lets files be downloaded; false until known,
 * so no button shows that would then be refused.
 */
export function useFileDownloads(): boolean {
  const { data } = useQuery({
    queryKey: ["settings", "security"],
    queryFn: () => unwrap(api.GET("/settings/security")),
    staleTime: 60_000,
  });
  return data?.fileDownloads ?? false;
}
