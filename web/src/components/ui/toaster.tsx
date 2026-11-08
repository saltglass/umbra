import { Toaster as Sonner } from "sonner";

/**
 * Where toasts appear (umbra.css .toast): raised panels at the bottom
 * right, with an action button such as Undo. Call toast() from "sonner"
 * to show one. Mounted once, in the app shell.
 */
export function Toaster() {
  return (
    <Sonner
      position="bottom-right"
      gap={8}
      toastOptions={{
        unstyled: true,
        classNames: {
          toast:
            "flex w-[min(360px,calc(100vw-32px))] items-center gap-2.5 rounded-md border border-border-2 bg-raised px-3 py-2.5 font-medium text-fg shadow-pop",
          content: "min-w-0",
          title: "text-[13px]",
          description: "text-xs font-normal text-fg-2 [overflow-wrap:anywhere]",
          icon: "[&_svg]:size-4",
          success: "[&_[data-icon]]:text-ok",
          error: "[&_[data-icon]]:text-bad",
          warning: "[&_[data-icon]]:text-warn",
          info: "[&_[data-icon]]:text-info",
          actionButton:
            "ml-auto h-[26px] shrink-0 cursor-pointer whitespace-nowrap rounded-sm border border-border-2 bg-panel-2 px-2.5 text-xs font-semibold text-fg hover:bg-panel",
          cancelButton:
            "h-[26px] shrink-0 cursor-pointer whitespace-nowrap rounded-sm px-2 text-xs text-fg-2",
        },
      }}
    />
  );
}
