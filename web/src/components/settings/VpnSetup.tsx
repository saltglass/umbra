import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Upload } from "lucide-react";
import { useRef, useState } from "react";
import { toast } from "sonner";
import { api, RequestError, unwrap } from "@/api/client";
import { errorText, vpnQuery } from "@/hooks/torrents";

/**
 * The two answers to "no VPN yet", shared by Settings → VPN and the desktop
 * app's first launch: saving a .conf, and starting without one.
 */

/** Drop a .conf or choose one; it's saved at once, and problems show below. */
export function VpnUpload({ another, onSaved }: { another?: boolean; onSaved?: () => void }) {
  const qc = useQueryClient();
  const fileRef = useRef<HTMLInputElement>(null);
  const [problem, setProblem] = useState<string>();
  const upload = useMutation({
    mutationFn: (config: string) => unwrap(api.POST("/vpn/configs", { body: { config } })),
    onSuccess: (added) => {
      setProblem(undefined);
      toast.success(
        added.inUse
          ? "VPN config saved; connecting"
          : `Saved ${added.name}. “Use this one” switches to it.`,
      );
      void qc.invalidateQueries({ queryKey: vpnQuery.queryKey });
      onSaved?.();
    },
    onError: (err) =>
      setProblem(err instanceof RequestError ? (err.fields.config ?? err.message) : errorText(err)),
  });
  const readFile = async (f: File | undefined) => {
    if (!f) return;
    upload.mutate(await f.text());
  };
  return (
    <>
      <button
        type="button"
        onClick={() => fileRef.current?.click()}
        onDragOver={(e) => e.preventDefault()}
        onDrop={(e) => {
          e.preventDefault();
          void readFile(e.dataTransfer.files[0]);
        }}
        className="flex h-[74px] w-full cursor-pointer items-center justify-center gap-2.5 rounded-md border-[1.5px] border-dashed border-border-2 bg-panel-2 text-fg-2"
      >
        <Upload className="size-5" aria-hidden="true" />
        <span>
          {another ? "Drop another .conf here to save it, or " : "Drop your .conf here, or "}
          <span className="font-[550] text-accent-text">choose a file</span>
        </span>
      </button>
      <input
        ref={fileRef}
        type="file"
        accept=".conf,text/plain"
        hidden
        onChange={(e) => {
          void readFile(e.target.files?.[0]);
          e.target.value = "";
        }}
      />
      {problem && (
        <p role="alert" className="mt-2 mb-0 text-[12.5px] text-bad">
          {problem}
        </p>
      )}
    </>
  );
}

/** "Start without VPN": lets held torrents run on the normal connection. */
export function useStartWithoutVpn(onStarted?: () => void) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => unwrap(api.POST("/vpn/start-without")),
    onSuccess: () => {
      toast.success("Started without a VPN: peers now see your own address");
      void qc.invalidateQueries({ queryKey: vpnQuery.queryKey });
      onStarted?.();
    },
    onError: (err) => toast.error(errorText(err)),
  });
}
