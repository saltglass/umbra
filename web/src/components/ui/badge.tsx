import { cva, type VariantProps } from "class-variance-authority";
import type * as React from "react";
import { cn } from "@/lib/utils";

/**
 * Small labels from the design (umbra.css .badge, .tag, .dot, .kbd).
 * Badge: a rounded pill for counts and flags ("Encrypted", tab counts).
 * Tag: a squarer label for a torrent's tags. Dot: a status light, with a
 * soft halo in its colour. Kbd: a keyboard key in menus and the search box.
 */
const badgeVariants = cva(
  "inline-flex items-center gap-1 whitespace-nowrap rounded-full border font-medium [&_svg]:size-3.5",
  {
    variants: {
      tone: {
        default: "border-border bg-raised text-fg-2",
        ok: "border-transparent bg-ok-bg text-ok",
        warn: "border-transparent bg-warn-bg text-warn",
        bad: "border-transparent bg-bad-bg text-bad",
        info: "border-transparent bg-info-bg text-info",
        accent: "border-transparent bg-accent/15 text-accent-text",
      },
      /** sm: the count in a tab. */
      size: { default: "h-5 px-[7px] text-[11.5px]", sm: "h-[17px] px-1.5 text-[11px]" },
    },
    defaultVariants: { tone: "default", size: "default" },
  },
);

export function Badge({
  className,
  tone,
  size,
  ...props
}: React.ComponentProps<"span"> & VariantProps<typeof badgeVariants>) {
  return <span className={cn(badgeVariants({ tone, size }), className)} {...props} />;
}

export function Tag({ className, ...props }: React.ComponentProps<"span">) {
  return (
    <span
      className={cn(
        "inline-flex h-[18px] items-center rounded-xs border border-border bg-raised px-1.5 text-[11.5px] text-fg-2",
        className,
      )}
      {...props}
    />
  );
}

const dotTones = {
  none: "bg-fg-3",
  ok: "bg-ok shadow-[0_0_0_3px_var(--ok-bg)]",
  warn: "bg-warn shadow-[0_0_0_3px_var(--warn-bg)]",
  bad: "bg-bad shadow-[0_0_0_3px_var(--bad-bg)]",
  info: "bg-info shadow-[0_0_0_3px_var(--info-bg)]",
} as const;

export function Dot({
  tone = "none",
  className,
  ...props
}: React.ComponentProps<"span"> & { tone?: keyof typeof dotTones }) {
  return (
    <span
      aria-hidden="true"
      className={cn("inline-block size-2 flex-none rounded-full", dotTones[tone], className)}
      {...props}
    />
  );
}

export function Kbd({ className, ...props }: React.ComponentProps<"kbd">) {
  return (
    <kbd
      className={cn(
        "rounded-xs border border-border-2 bg-panel-2 px-[5px] font-mono text-[11px] font-medium leading-[17px] text-fg-3",
        className,
      )}
      {...props}
    />
  );
}
