import { cva, type VariantProps } from "class-variance-authority";
import { Slot } from "radix-ui";
import type * as React from "react";
import { cn } from "@/lib/utils";

/**
 * Buttons as the design draws them (umbra.css .btn): 30px tall, 7px corners.
 * "primary" is the gradient with dark ink text (white fails contrast on the
 * cyan end); "danger" is solid red for confirming destructive actions;
 * "dangerGhost" is red text for the action that leads there.
 */
const buttonVariants = cva(
  "inline-flex cursor-pointer items-center justify-center gap-1.5 whitespace-nowrap rounded-sm border text-[13px] font-medium disabled:pointer-events-none disabled:opacity-45 focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-[var(--focus-ring)] [&_svg]:size-4 [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        default: "border-border-2 bg-panel-2 text-fg hover:bg-raised",
        primary: "border-transparent bg-grad font-semibold text-ink",
        ghost: "border-transparent bg-transparent text-fg-2 hover:bg-hover hover:text-fg",
        danger: "border-transparent bg-bad-solid font-semibold text-white",
        dangerGhost: "border-border-2 bg-panel-2 text-bad hover:bg-raised",
      },
      size: {
        default: "h-[30px] px-[11px]",
        lg: "h-9 px-4 text-sm",
        icon: "size-[30px] p-0",
      },
    },
    compoundVariants: [{ variant: "primary", size: "default", className: "px-3.5" }],
    defaultVariants: { variant: "default", size: "default" },
  },
);

export function Button({
  className,
  variant,
  size,
  asChild = false,
  ...props
}: React.ComponentProps<"button"> & VariantProps<typeof buttonVariants> & { asChild?: boolean }) {
  const Comp = asChild ? Slot.Root : "button";
  return <Comp className={cn(buttonVariants({ variant, size }), className)} {...props} />;
}
