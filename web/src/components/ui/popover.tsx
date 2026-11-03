import { Popover as Primitive } from "radix-ui";
import type * as React from "react";
import { cn } from "@/lib/utils";
import { popupClass } from "./menu";

/** A small panel by its button (umbra.css .pop): speed limits, VPN details, Columns. */
export const Popover = Primitive.Root;
export const PopoverTrigger = Primitive.Trigger;
export const PopoverAnchor = Primitive.Anchor;
export const PopoverClose = Primitive.Close;

export function PopoverContent({
  className,
  sideOffset = 6,
  align = "end",
  ...props
}: React.ComponentProps<typeof Primitive.Content>) {
  return (
    <Primitive.Portal>
      <Primitive.Content
        sideOffset={sideOffset}
        align={align}
        className={cn(popupClass, "p-3.5", className)}
        {...props}
      />
    </Primitive.Portal>
  );
}
