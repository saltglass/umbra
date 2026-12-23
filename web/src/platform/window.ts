/**
 * Makes the page behave like an app's window, not a browser's tab. A web
 * view brings a browser's habits with it: a right-click menu with "Reload",
 * and shortcuts that reload, print, or go back to the page before Umbra's.
 * Copying, pasting, zooming and Umbra's own menus and shortcuts stay.
 * Returns what undoes it (for tests).
 */
export function behaveLikeAnApp(): () => void {
  // On the window, after the page's own handlers have seen each event.
  window.addEventListener("contextmenu", onContextMenu);
  window.addEventListener("keydown", onKeyDown);
  window.addEventListener("mousedown", onMouseButton);
  window.addEventListener("mouseup", onMouseButton);
  document.documentElement.classList.add("app-window"); // globals.css
  return () => {
    window.removeEventListener("contextmenu", onContextMenu);
    window.removeEventListener("keydown", onKeyDown);
    window.removeEventListener("mousedown", onMouseButton);
    window.removeEventListener("mouseup", onMouseButton);
    document.documentElement.classList.remove("app-window");
  };
}

/** Text boxes keep the system's menu: it's how many people paste. */
function onContextMenu(e: MouseEvent) {
  const box = (e.target as Element | null)?.closest?.(
    "input, textarea, [contenteditable]:not([contenteditable=false])",
  );
  if (!box) e.preventDefault();
}

/** Whether a key press is one of the browser's own that has no place here. */
export function isBrowserKey(
  e: Pick<KeyboardEvent, "key" | "ctrlKey" | "metaKey" | "altKey">,
): boolean {
  const mod = e.ctrlKey || e.metaKey;
  const key = e.key.toLowerCase();
  if (["f5", "browserback", "browserforward", "browserrefresh"].includes(key)) return true;
  // Reload, print; on a Mac, ⌘[ and ⌘] go back and forward.
  if (mod && !e.altKey && (key === "r" || key === "p")) return true;
  if (e.metaKey && (key === "[" || key === "]")) return true;
  return e.altKey && !mod && (key === "arrowleft" || key === "arrowright");
}

function onKeyDown(e: KeyboardEvent) {
  if (isBrowserKey(e)) e.preventDefault();
}

/** A mouse's back and forward buttons. */
function onMouseButton(e: MouseEvent) {
  if (e.button === 3 || e.button === 4) e.preventDefault();
}
