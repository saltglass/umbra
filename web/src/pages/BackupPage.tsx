import { useMutation } from "@tanstack/react-query";
import { Download } from "lucide-react";
import { api, unwrap } from "@/api/client";
import { Row, Section, SettingsPage } from "@/components/settings/parts";
import { Button } from "@/components/ui/button";
import { Notice } from "@/components/ui/notice";
import { errorText } from "@/hooks/torrents";

/** The name the server offers the file under, from Content-Disposition. */
function offeredName(res: Response): string {
  const m = /filename="([^"]+)"/.exec(res.headers.get("Content-Disposition") ?? "");
  return m?.[1] ?? "umbra-backup.tar.gz";
}

/** Hands the browser a file to save. */
function save(blob: Blob, name: string) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10_000);
}

/**
 * System → Backup (M6): a backup made by hand, when someone wants one (Dan,
 * 2026-11-01: a BitTorrent client needs no schedule). Not drawn in the
 * design; built in the style of the settings pages. Putting it back is
 * `umbra restore`, on the server, so this page only explains it.
 */
export function BackupPage() {
  const backup = useMutation({
    mutationFn: async () => {
      const p = api.GET("/system/backup", { parseAs: "blob" });
      const { response } = await p;
      const blob = await unwrap(p);
      save(blob as Blob, offeredName(response));
      return offeredName(response);
    },
  });
  return (
    <SettingsPage
      title="Backup"
      lead="A copy of Umbra's settings and torrent list, to put back if its data folder is ever lost. Your downloaded files aren't in it."
    >
      <Section
        title="Download a backup"
        description="The settings, accounts and app password, the categories, and every torrent with its folder, tags, limits and how much of it is already downloaded."
      >
        <Row
          label="Back up now"
          help={
            backup.isError ? (
              <span role="alert" className="text-bad">
                {errorText(backup.error)}
              </span>
            ) : backup.isSuccess ? (
              <span role="status">Saved as {backup.data}.</span>
            ) : (
              "Makes one file, a few MB for most libraries, and saves it from your browser."
            )
          }
        >
          <Button variant="primary" disabled={backup.isPending} onClick={() => backup.mutate()}>
            <Download aria-hidden="true" />
            {backup.isPending ? "Making it…" : "Download"}
          </Button>
        </Row>
        <div className="border-t border-border px-[18px] py-[13px]">
          <Notice tone="warn">
            Keep it somewhere safe: it holds your accounts and settings. Stored passwords (the app
            password, the VPN config) are encrypted with Umbra's secret key, which isn't in the
            backup. If you don't set UMBRA_SECRET_KEY, keep a copy of secret.key from the data
            folder with your backups: without it, those passwords have to be entered again.
          </Notice>
        </div>
      </Section>
      <Section
        title="Putting it back"
        description="On the server, into a new, empty data folder; Umbra refuses to restore over one in use."
      >
        <ol className="m-0 list-decimal space-y-1.5 border-t border-border py-[13px] pr-[18px] pl-[38px] text-[13px] text-fg-2">
          <li>Stop Umbra.</li>
          <li>
            Run <code className="font-mono text-xs text-fg">umbra restore</code> with the backup
            file and an empty data folder. In Docker, with a new volume:
            <pre className="mt-1.5 mb-0 overflow-x-auto rounded-sm bg-bg border border-border px-2.5 py-2 font-mono text-xs text-fg">
              {
                'docker run --rm -v umbra-new:/config -v "$PWD:/backup" \\\n  ghcr.io/saltglass/umbra restore /backup/umbra-backup-….tar.gz'
              }
            </pre>
          </li>
          <li>
            Put the secret key back, if you don't set UMBRA_SECRET_KEY: copy secret.key into the new
            data folder. The restore says whether the key matches.
          </li>
          <li>Start Umbra on the new data folder. Torrents carry on where they were.</li>
        </ol>
      </Section>
    </SettingsPage>
  );
}
