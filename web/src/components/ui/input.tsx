import type * as React from "react";
import { cn } from "@/lib/utils";

/** Text box as the design draws it (umbra.css .input): 32px, violet focus halo. */
export const controlClass =
  "h-8 w-full rounded-sm border border-border-2 bg-panel-2 px-2.5 text-[13px] text-fg outline-none placeholder:text-fg-3 focus:border-accent focus:shadow-[0_0_0_3px_var(--focus-ring)] disabled:opacity-50 aria-invalid:border-bad";

export function Input({ className, ...props }: React.ComponentProps<"input">) {
  return <input className={cn(controlClass, className)} {...props} />;
}
