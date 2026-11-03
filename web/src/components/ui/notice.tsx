import { AlertTriangle, CircleAlert, Info } from "lucide-react";
import type * as React from "react";
import { cn } from "@/lib/utils";

/**
 * Notice: a tinted box inside a dialog or page, with an icon ("Already
 * added", warnings in Settings) (umbra.css .notice).
 * Banner: a full-width strip under the top bar for problems affecting
 * everything (VPN down, disk nearly full) (.banner).
 */
const tones = {
  info: { box: "bg-info-bg", icon: "text-info", Icon: Info },
  warn: { box: "bg-warn-bg", icon: "text-warn", Icon: AlertTriangle },
  bad: { box: "bg-bad-bg", icon: "text-bad", Icon: CircleAlert },
} as const;

export function Notice({
  tone = "info",
  className,
  children,
  ...props
}: React.ComponentProps<"div"> & { tone?: keyof typeof tones }) {
  const t = tones[tone];
  return (
    <div
      role={tone === "info" ? "status" : "alert"}
      className={cn(
        "flex items-start gap-2.5 rounded-md px-3 py-2.5 text-[12.5px] leading-[1.45] text-fg",
        t.box,
        className,
      )}
      {...props}
    >
      <t.Icon className={cn("mt-px size-4 flex-none", t.icon)} aria-hidden="true" />
      <div className="flex min-w-0 flex-1 items-start gap-3">{children}</div>
    </div>
  );
}

const bannerTones = {
  bad: "border-bad/30 bg-bad-bg text-bad",
  warn: "border-warn/30 bg-warn-bg text-warn",
} as const;

export function Banner({
  tone,
  className,
  children,
  ...props
}: React.ComponentProps<"div"> & { tone: keyof typeof bannerTones }) {
  const Icon = tone === "bad" ? CircleAlert : AlertTriangle;
  return (
    <div
      role="alert"
      className={cn(
        "flex min-h-10 flex-none flex-wrap items-center gap-2.5 border-b px-4 py-1.5 font-medium",
        "[&_button]:h-[26px] [&_button]:text-xs",
        bannerTones[tone],
        className,
      )}
      {...props}
    >
      <Icon className="size-4 flex-none" aria-hidden="true" />
      {children}
    </div>
  );
}
