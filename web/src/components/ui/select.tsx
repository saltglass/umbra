import { Check, ChevronDown } from "lucide-react";
import { Select as Primitive } from "radix-ui";
import type * as React from "react";
import { cn } from "@/lib/utils";
import { popupClass } from "./menu";

/**
 * A choice from a list (umbra.css .select): category, file priority, the
 * Logs page's torrent picker. The list opens as a menu-style popup.
 */
export const Select = Primitive.Root;
export const SelectGroup = Primitive.Group;
export const SelectValue = Primitive.Value;

export function SelectTrigger({
  className,
  children,
  size = "default",
  ...props
}: React.ComponentProps<typeof Primitive.Trigger> & { size?: "default" | "sm" }) {
  return (
    <Primitive.Trigger
      className={cn(
        "flex w-full cursor-pointer items-center justify-between gap-2 rounded-sm border border-border-2 bg-panel-2 px-2.5 text-[13px] text-fg outline-none",
        "focus-visible:border-accent focus-visible:shadow-[0_0_0_3px_var(--focus-ring)] disabled:opacity-50 data-[placeholder]:text-fg-3",
        size === "sm" ? "h-6 px-2 text-xs" : "h-8",
        "[&>span]:truncate",
        className,
      )}
      {...props}
    >
      {children}
      <Primitive.Icon asChild>
        <ChevronDown className="size-3.5 flex-none text-fg-3" aria-hidden="true" />
      </Primitive.Icon>
    </Primitive.Trigger>
  );
}

export function SelectContent({
  className,
  children,
  position = "popper",
  ...props
}: React.ComponentProps<typeof Primitive.Content>) {
  return (
    <Primitive.Portal>
      <Primitive.Content
        position={position}
        sideOffset={4}
        className={cn(
          popupClass,
          "max-h-[min(320px,var(--radix-select-content-available-height))] min-w-[var(--radix-select-trigger-width)]",
          className,
        )}
        {...props}
      >
        <Primitive.Viewport>{children}</Primitive.Viewport>
      </Primitive.Content>
    </Primitive.Portal>
  );
}

export function SelectItem({
  className,
  children,
  ...props
}: React.ComponentProps<typeof Primitive.Item>) {
  return (
    <Primitive.Item
      className={cn(
        "flex h-[30px] cursor-pointer select-none items-center gap-[9px] rounded-sm pr-8 pl-[9px] text-[13px] outline-none",
        "relative data-[highlighted]:bg-hover data-[disabled]:opacity-45",
        className,
      )}
      {...props}
    >
      <Primitive.ItemText>{children}</Primitive.ItemText>
      <Primitive.ItemIndicator className="absolute right-2.5">
        <Check className="size-4 text-accent-text" aria-hidden="true" />
      </Primitive.ItemIndicator>
    </Primitive.Item>
  );
}
