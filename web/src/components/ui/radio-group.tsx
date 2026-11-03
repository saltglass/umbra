import { RadioGroup as Primitive } from "radix-ui";
import type * as React from "react";
import { cn } from "@/lib/utils";

/**
 * Radio buttons (umbra.css .radio), and the option cards the Remove dialog
 * is made of (.opt): a bordered choice with a title and a line of help,
 * violet when chosen, red-edged for the destructive one.
 */
export function RadioGroup({ className, ...props }: React.ComponentProps<typeof Primitive.Root>) {
  return <Primitive.Root className={cn("flex flex-col gap-2", className)} {...props} />;
}

export function RadioItem({ className, ...props }: React.ComponentProps<typeof Primitive.Item>) {
  return (
    <Primitive.Item
      className={cn(
        "flex size-4 flex-none cursor-pointer items-center justify-center rounded-full border-[1.5px] border-border-2 outline-none",
        "focus-visible:shadow-[0_0_0_3px_var(--focus-ring)] data-[state=checked]:border-accent",
        className,
      )}
      {...props}
    >
      <Primitive.Indicator className="size-2 rounded-full bg-grad" />
    </Primitive.Item>
  );
}

export function RadioOption({
  value,
  title,
  description,
  danger = false,
  className,
}: {
  value: string;
  title: React.ReactNode;
  description?: React.ReactNode;
  /** The destructive choice: its title and edge are red. */
  danger?: boolean;
  className?: string;
}) {
  const id = `opt-${value}`;
  return (
    <label
      htmlFor={id}
      className={cn(
        "flex cursor-pointer gap-3 rounded-md border border-border-2 bg-panel-2 px-3.5 py-3",
        "has-[[data-state=checked]]:border-accent has-[[data-state=checked]]:bg-sel",
        danger && "border-bad/45 has-[[data-state=checked]]:border-bad",
        className,
      )}
    >
      <RadioItem id={id} value={value} className="mt-0.5" />
      <span className="min-w-0">
        <span className={cn("block font-semibold", danger && "text-bad")}>{title}</span>
        {description && <span className="mt-0.5 block text-[12.5px] text-fg-2">{description}</span>}
      </span>
    </label>
  );
}
