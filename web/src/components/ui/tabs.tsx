import { Tabs as Primitive } from "radix-ui";
import type * as React from "react";
import { cn } from "@/lib/utils";

/**
 * Tabs (umbra.css .tabs, .tab): the detail panel's General, Trackers,
 * Peers and Files. The open tab is underlined with the gradient. A count
 * goes in a Badge size="sm" inside the trigger.
 */
export const Tabs = Primitive.Root;

export function TabsList({ className, ...props }: React.ComponentProps<typeof Primitive.List>) {
  return (
    <Primitive.List
      className={cn(
        "flex h-9 flex-none items-end gap-0.5 border-b border-border px-2.5",
        className,
      )}
      {...props}
    />
  );
}

export function TabsTrigger({
  className,
  ...props
}: React.ComponentProps<typeof Primitive.Trigger>) {
  return (
    <Primitive.Trigger
      className={cn(
        "-mb-px inline-flex h-[35px] cursor-pointer items-center gap-1.5 border-0 border-b-2 border-transparent bg-transparent px-3 font-medium text-fg-2 outline-none",
        "hover:text-fg focus-visible:text-fg focus-visible:shadow-[inset_0_0_0_2px_var(--focus-ring)]",
        "data-[state=active]:text-fg data-[state=active]:[border-image:var(--grad)_1]",
        className,
      )}
      {...props}
    />
  );
}

export function TabsContent({
  className,
  ...props
}: React.ComponentProps<typeof Primitive.Content>) {
  return <Primitive.Content className={cn("min-h-0 flex-1 outline-none", className)} {...props} />;
}
