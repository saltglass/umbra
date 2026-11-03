import { X } from "lucide-react";
import { Dialog as Primitive } from "radix-ui";
import type * as React from "react";
import { cn } from "@/lib/utils";
import { Button } from "./button";

/**
 * Dialogs (umbra.css .scrim, .dialog, .dh, .db, .df): Add and Remove. A
 * header with a title, a line of description and a close button; a body;
 * a footer strip for the buttons. Sheet is the phone menu, sliding in from
 * the left.
 */
export const Dialog = Primitive.Root;
export const DialogTrigger = Primitive.Trigger;
export const DialogClose = Primitive.Close;

function Scrim() {
  return <Primitive.Overlay className="fixed inset-0 z-50 bg-[var(--scrim)]" />;
}

export function DialogContent({
  className,
  width = 560,
  ...props
}: React.ComponentProps<typeof Primitive.Content> & { width?: number }) {
  return (
    <Primitive.Portal>
      <Scrim />
      <Primitive.Content
        style={{ width: `min(${width}px, calc(100vw - 32px))` }}
        className={cn(
          "fixed top-1/2 left-1/2 z-[60] flex max-h-[calc(100dvh-32px)] -translate-x-1/2 -translate-y-1/2 flex-col overflow-hidden",
          "rounded-lg border border-border-2 bg-panel text-fg shadow-pop outline-none",
          className,
        )}
        {...props}
      />
    </Primitive.Portal>
  );
}

export function DialogHeader({
  title,
  description,
  className,
}: {
  title: React.ReactNode;
  description?: React.ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("flex items-start justify-between gap-3 px-5 pt-[18px] pb-3", className)}>
      <div className="min-w-0">
        <Primitive.Title className="m-0 font-display text-[17px] font-semibold tracking-[-0.01em]">
          {title}
        </Primitive.Title>
        {description ? (
          <Primitive.Description className="mt-[3px] mb-0 text-[13px] text-fg-2">
            {description}
          </Primitive.Description>
        ) : (
          <Primitive.Description className="sr-only">{title}</Primitive.Description>
        )}
      </div>
      <Primitive.Close asChild>
        <Button variant="ghost" size="icon" aria-label="Close">
          <X aria-hidden="true" />
        </Button>
      </Primitive.Close>
    </div>
  );
}

export function DialogBody({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      className={cn("flex min-h-0 flex-col gap-3.5 overflow-auto px-5 pt-1 pb-4", className)}
      {...props}
    />
  );
}

export function DialogFooter({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      className={cn(
        "flex items-center gap-2 border-t border-border bg-panel-2 px-5 py-3",
        className,
      )}
      {...props}
    />
  );
}

export function SheetContent({
  className,
  title,
  children,
  ...props
}: React.ComponentProps<typeof Primitive.Content> & { title: string }) {
  return (
    <Primitive.Portal>
      <Scrim />
      <Primitive.Content
        className={cn(
          "fixed inset-y-0 left-0 z-[60] flex w-[min(300px,85vw)] flex-col gap-1 border-r border-border-2 bg-panel p-3 text-fg shadow-pop outline-none",
          "pt-[max(12px,env(safe-area-inset-top))] pb-[max(12px,env(safe-area-inset-bottom))]",
          className,
        )}
        {...props}
      >
        <Primitive.Title className="sr-only">{title}</Primitive.Title>
        <Primitive.Description className="sr-only">{title}</Primitive.Description>
        {children}
      </Primitive.Content>
    </Primitive.Portal>
  );
}
