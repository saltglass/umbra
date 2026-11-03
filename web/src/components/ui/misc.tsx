import type * as React from "react";
import { cn } from "@/lib/utils";
import { controlClass } from "./input";

/**
 * Small pieces from the design: Spinner (.spin), Skeleton (.skel, a grey
 * bar while something loads), Card (.card), Textarea (.input as a box, for
 * pasted magnet links), and Field (a label, the control, a line of help
 * and the field's error, wired for screen readers).
 */
export function Spinner({ className, label = "Loading" }: { className?: string; label?: string }) {
  return (
    <span
      role="status"
      aria-label={label}
      className={cn(
        "inline-block size-3.5 flex-none animate-spin rounded-full border-2 border-track border-t-accent-2 motion-reduce:animate-none",
        className,
      )}
    />
  );
}

export function Skeleton({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div aria-hidden="true" className={cn("h-2.5 rounded-xs bg-track", className)} {...props} />
  );
}

export function Card({ className, ...props }: React.ComponentProps<"div">) {
  return <div className={cn("rounded-lg border border-border bg-panel", className)} {...props} />;
}

export function Textarea({ className, ...props }: React.ComponentProps<"textarea">) {
  return (
    <textarea
      className={cn(controlClass, "h-auto resize-none px-2.5 py-2 leading-normal", className)}
      {...props}
    />
  );
}

export function Field({
  id,
  label,
  help,
  error,
  children,
  className,
}: {
  /** The control's id; the label points at it. */
  id: string;
  label: React.ReactNode;
  help?: React.ReactNode;
  error?: string;
  /** The control, given id, aria-describedby and aria-invalid by the caller. */
  children: React.ReactNode;
  className?: string;
}) {
  return (
    <div className={className}>
      <label htmlFor={id} className="mb-1.5 block text-xs font-semibold text-fg-2">
        {label}
      </label>
      {children}
      {error ? (
        <p id={`${id}-error`} className="mt-[5px] mb-0 text-xs leading-[1.45] text-bad">
          {error}
        </p>
      ) : help ? (
        <p id={`${id}-help`} className="mt-[5px] mb-0 text-xs leading-[1.45] text-fg-3">
          {help}
        </p>
      ) : null}
    </div>
  );
}

/** The aria-describedby a Field's control should carry. */
export function fieldDescribedBy(id: string, f: { help?: unknown; error?: string }) {
  if (f.error) return `${id}-error`;
  return f.help ? `${id}-help` : undefined;
}
