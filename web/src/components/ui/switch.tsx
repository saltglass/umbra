import { Switch as Primitive } from "radix-ui";
import type * as React from "react";
import { cn } from "@/lib/utils";

/** On/off switch (umbra.css .sw): the gradient with a white knob when on. */
export function Switch({ className, ...props }: React.ComponentProps<typeof Primitive.Root>) {
  return (
    <Primitive.Root
      className={cn(
        "relative inline-flex h-5 w-[34px] flex-none cursor-pointer items-center rounded-full border border-border-2 bg-track outline-none",
        "focus-visible:shadow-[0_0_0_3px_var(--focus-ring)] disabled:cursor-default disabled:opacity-45",
        "data-[state=checked]:border-transparent data-[state=checked]:bg-grad",
        className,
      )}
      {...props}
    >
      <Primitive.Thumb
        className={cn(
          "block size-3.5 translate-x-[2px] rounded-full bg-fg-2 transition-transform duration-150",
          "data-[state=checked]:translate-x-[16px] data-[state=checked]:bg-white",
        )}
      />
    </Primitive.Root>
  );
}
