import { Check, Minus } from "lucide-react";
import { Checkbox as Primitive } from "radix-ui";
import type * as React from "react";
import { cn } from "@/lib/utils";

/**
 * Checkbox (umbra.css .cb): ticked is the gradient, "some" (a folder with
 * some files chosen) is solid violet with a dash. Pass
 * checked="indeterminate" for that.
 */
export function Checkbox({ className, ...props }: React.ComponentProps<typeof Primitive.Root>) {
  return (
    <Primitive.Root
      className={cn(
        "peer inline-flex size-4 flex-none cursor-pointer items-center justify-center rounded-xs border-[1.5px] border-border-2 bg-panel-2 text-ink outline-none",
        "focus-visible:shadow-[0_0_0_3px_var(--focus-ring)] disabled:cursor-default disabled:opacity-45",
        "data-[state=checked]:border-transparent data-[state=checked]:bg-grad",
        "data-[state=indeterminate]:border-transparent data-[state=indeterminate]:bg-accent",
        className,
      )}
      {...props}
    >
      <Primitive.Indicator className="group flex items-center justify-center">
        <Check
          className="size-3 group-data-[state=indeterminate]:hidden"
          strokeWidth={3}
          aria-hidden="true"
        />
        <Minus
          className="hidden size-3 group-data-[state=indeterminate]:block"
          strokeWidth={3}
          aria-hidden="true"
        />
      </Primitive.Indicator>
    </Primitive.Root>
  );
}
