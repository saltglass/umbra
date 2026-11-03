import { Check, ChevronRight } from "lucide-react";
import { ContextMenu as CM, DropdownMenu as DM } from "radix-ui";
import type * as React from "react";
import { cn } from "@/lib/utils";

/**
 * Menus (umbra.css .pop, .mi, .msep): the account menu, the bulk "More"
 * menu and the right-click menu share these looks. A popup is a raised
 * panel; items are 30px rows with an icon, a label and an optional
 * keyboard hint; "danger" items (Remove) are red.
 */
export const popupClass =
  "z-[70] min-w-[180px] rounded-md border border-border-2 bg-raised p-1.5 text-fg shadow-pop outline-none";

const itemClass = cn(
  "flex h-[30px] cursor-pointer select-none items-center gap-[9px] whitespace-nowrap rounded-sm px-[9px] text-[13px] outline-none",
  "data-[highlighted]:bg-hover data-[disabled]:pointer-events-none data-[disabled]:opacity-45",
  "[&_svg]:size-4 [&_svg]:text-fg-2",
);

const dangerClass = "text-bad [&_svg]:text-bad";

const separatorClass = "mx-1 my-[5px] h-px bg-border";

/** A keyboard hint at the end of an item. */
export function MenuShortcut({ className, ...props }: React.ComponentProps<"span">) {
  return (
    <span
      className={cn(
        "ml-auto rounded-xs border border-border-2 bg-panel-2 px-[5px] font-mono text-[11px] leading-[17px] text-fg-3",
        className,
      )}
      {...props}
    />
  );
}

// ---- dropdown menus (opened by a button)

export const DropdownMenu = DM.Root;
export const DropdownMenuTrigger = DM.Trigger;
export const DropdownMenuGroup = DM.Group;
export const DropdownMenuSub = DM.Sub;

export function DropdownMenuContent({
  className,
  sideOffset = 6,
  ...props
}: React.ComponentProps<typeof DM.Content>) {
  return (
    <DM.Portal>
      <DM.Content sideOffset={sideOffset} className={cn(popupClass, className)} {...props} />
    </DM.Portal>
  );
}

export function DropdownMenuItem({
  className,
  danger,
  ...props
}: React.ComponentProps<typeof DM.Item> & { danger?: boolean }) {
  return <DM.Item className={cn(itemClass, danger && dangerClass, className)} {...props} />;
}

export function DropdownMenuCheckboxItem({
  className,
  children,
  ...props
}: React.ComponentProps<typeof DM.CheckboxItem>) {
  return (
    <DM.CheckboxItem className={cn(itemClass, "pr-8", className)} {...props}>
      {children}
      <DM.ItemIndicator className="ml-auto">
        <Check className="!text-accent-text" aria-hidden="true" />
      </DM.ItemIndicator>
    </DM.CheckboxItem>
  );
}

export const DropdownMenuRadioGroup = DM.RadioGroup;

/** One of a set of choices (the theme): a tick marks the chosen one. */
export function DropdownMenuRadioItem({
  className,
  children,
  ...props
}: React.ComponentProps<typeof DM.RadioItem>) {
  return (
    <DM.RadioItem className={cn(itemClass, "group", className)} {...props}>
      <Check
        className="invisible !text-accent-text group-data-[state=checked]:visible"
        aria-hidden="true"
      />
      {children}
    </DM.RadioItem>
  );
}

export function DropdownMenuLabel({ className, ...props }: React.ComponentProps<typeof DM.Label>) {
  return (
    <DM.Label
      className={cn("px-[9px] pt-1.5 pb-1 text-[11.5px] font-semibold text-fg-3", className)}
      {...props}
    />
  );
}

export function DropdownMenuSeparator({
  className,
  ...props
}: React.ComponentProps<typeof DM.Separator>) {
  return <DM.Separator className={cn(separatorClass, className)} {...props} />;
}

export function DropdownMenuSubTrigger({
  className,
  children,
  ...props
}: React.ComponentProps<typeof DM.SubTrigger>) {
  return (
    <DM.SubTrigger className={cn(itemClass, "data-[state=open]:bg-hover", className)} {...props}>
      {children}
      <ChevronRight className="ml-auto" aria-hidden="true" />
    </DM.SubTrigger>
  );
}

export function DropdownMenuSubContent({
  className,
  ...props
}: React.ComponentProps<typeof DM.SubContent>) {
  return (
    <DM.Portal>
      <DM.SubContent sideOffset={4} className={cn(popupClass, className)} {...props} />
    </DM.Portal>
  );
}

// ---- context menus (opened by a right-click or a long press)

export const ContextMenu = CM.Root;
export const ContextMenuTrigger = CM.Trigger;
export const ContextMenuSub = CM.Sub;

export function ContextMenuContent({
  className,
  ...props
}: React.ComponentProps<typeof CM.Content>) {
  return (
    <CM.Portal>
      <CM.Content className={cn(popupClass, className)} {...props} />
    </CM.Portal>
  );
}

export function ContextMenuItem({
  className,
  danger,
  ...props
}: React.ComponentProps<typeof CM.Item> & { danger?: boolean }) {
  return <CM.Item className={cn(itemClass, danger && dangerClass, className)} {...props} />;
}

export function ContextMenuSeparator({
  className,
  ...props
}: React.ComponentProps<typeof CM.Separator>) {
  return <CM.Separator className={cn(separatorClass, className)} {...props} />;
}

export function ContextMenuSubTrigger({
  className,
  children,
  ...props
}: React.ComponentProps<typeof CM.SubTrigger>) {
  return (
    <CM.SubTrigger className={cn(itemClass, "data-[state=open]:bg-hover", className)} {...props}>
      {children}
      <ChevronRight className="ml-auto" aria-hidden="true" />
    </CM.SubTrigger>
  );
}

export function ContextMenuSubContent({
  className,
  ...props
}: React.ComponentProps<typeof CM.SubContent>) {
  return (
    <CM.Portal>
      <CM.SubContent className={cn(popupClass, className)} {...props} />
    </CM.Portal>
  );
}
