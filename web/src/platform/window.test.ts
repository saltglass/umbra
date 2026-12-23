import { describe, expect, it } from "vitest";
import { choosePlatform } from ".";
import { isBrowserKey } from "./window";

const inApp = {
  setupRequired: false,
  authenticated: true,
  via: "launch",
  localLoginEnabled: true,
  ssoEnabled: false,
} as const;

/** Whether the page lets the web view act on an event at this element. */
function allowed(el: Element, e: Event) {
  document.body.replaceChildren(el);
  return el.dispatchEvent(e);
}
const el = (html: string) => {
  const d = document.createElement("div");
  d.innerHTML = html;
  return d.firstElementChild as Element;
};
const menu = () => new MouseEvent("contextmenu", { bubbles: true, cancelable: true });
const key = (init: KeyboardEventInit) =>
  new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...init });
const button = (n: number) =>
  new MouseEvent("mouseup", { bubbles: true, cancelable: true, button: n });

describe("the app's window", () => {
  it("leaves a browser alone", () => {
    expect(allowed(el("<p>x</p>"), menu())).toBe(true);
    expect(allowed(el("<p>x</p>"), key({ key: "F5" }))).toBe(true);
    expect(document.documentElement).not.toHaveClass("app-window");
  });

  it("has no browser menu, except in text boxes", () => {
    choosePlatform(inApp);
    expect(allowed(el("<p>x</p>"), menu())).toBe(false);
    for (const box of ["<input>", "<textarea></textarea>", '<div contenteditable="true"></div>'])
      expect(allowed(el(box), menu()), box).toBe(true);
    expect(document.documentElement).toHaveClass("app-window");
  });

  it("never reloads, prints or goes back", () => {
    choosePlatform(inApp);
    const p = el("<p>x</p>");
    expect(allowed(p, key({ key: "r", ctrlKey: true }))).toBe(false);
    expect(allowed(p, button(3))).toBe(false);
    expect(allowed(p, button(0))).toBe(true);
    const none = { ctrlKey: false, metaKey: false, altKey: false };
    for (const k of [
      { key: "F5" },
      { key: "R", ctrlKey: true },
      { key: "r", metaKey: true },
      { key: "p", ctrlKey: true },
      { key: "ArrowLeft", altKey: true },
      { key: "[", metaKey: true },
      { key: "BrowserBack" },
    ])
      expect(isBrowserKey({ ...none, ...k }), JSON.stringify(k)).toBe(true);
    // Umbra's own keys, and copying, pasting, zooming.
    for (const k of [
      { key: "a", ctrlKey: true },
      { key: "c", ctrlKey: true },
      { key: "v", metaKey: true },
      { key: "+", ctrlKey: true },
      { key: "ArrowUp", altKey: true },
      { key: "ArrowLeft" },
      { key: "r" },
      { key: "Delete" },
    ])
      expect(isBrowserKey({ ...none, ...k }), JSON.stringify(k)).toBe(false);
  });
});
