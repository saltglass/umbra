import { useEffect, useRef, useState } from "react";

/**
 * Adding from anywhere on the page (docs/ui-plan.md): pasting a magnet
 * link outside a text field, or dropping .torrent files on the window,
 * opens the Add dialog with it. While files are dragged over the window
 * the drop overlay shows.
 */
export function useAddFromAnywhere(open: (text: string, files: File[]) => void, enabled: boolean) {
  const [dragging, setDragging] = useState(false);
  const depth = useRef(0);
  const openRef = useRef(open);
  openRef.current = open;

  useEffect(() => {
    if (!enabled) return;
    const inField = (t: EventTarget | null) =>
      !!(t as HTMLElement | null)?.closest?.("input, textarea, [contenteditable=true]");
    const onPaste = (e: ClipboardEvent) => {
      if (inField(e.target)) return;
      const text = e.clipboardData?.getData("text") ?? "";
      const links = text
        .split(/\s+/)
        .filter((l) => l.startsWith("magnet:?"))
        .join("\n");
      if (links) {
        e.preventDefault();
        openRef.current(links, []);
      }
    };
    const hasFiles = (e: DragEvent) => !!e.dataTransfer?.types.includes("Files");
    const onEnter = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      depth.current++;
      setDragging(true);
    };
    const onLeave = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      depth.current = Math.max(0, depth.current - 1);
      if (depth.current === 0) setDragging(false);
    };
    const onOver = (e: DragEvent) => {
      if (hasFiles(e)) e.preventDefault(); // allows the drop
    };
    const onDrop = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      e.preventDefault();
      depth.current = 0;
      setDragging(false);
      const files = [...(e.dataTransfer?.files ?? [])];
      if (files.length) openRef.current("", files);
    };
    window.addEventListener("paste", onPaste);
    window.addEventListener("dragenter", onEnter);
    window.addEventListener("dragleave", onLeave);
    window.addEventListener("dragover", onOver);
    window.addEventListener("drop", onDrop);
    return () => {
      window.removeEventListener("paste", onPaste);
      window.removeEventListener("dragenter", onEnter);
      window.removeEventListener("dragleave", onLeave);
      window.removeEventListener("dragover", onOver);
      window.removeEventListener("drop", onDrop);
    };
  }, [enabled]);

  return dragging;
}
