import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AppearancePage } from "./AppearancePage";

/** A preferences store on a fake server: what the page reads, and every save. */
function fakePreferences(initial: Record<string, unknown> = {}) {
  let saved: Record<string, unknown> = initial;
  const puts: Record<string, unknown>[] = [];
  vi.stubGlobal("fetch", async (req: Request) => {
    const path = new URL(req.url).pathname.replace(/^\/api\/v1/, "");
    if (path !== "/me/preferences") return new Response(null, { status: 404 });
    if (req.method === "PUT") {
      saved = JSON.parse(await req.text());
      puts.push(saved);
    }
    return new Response(JSON.stringify(saved), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  });
  return { puts, last: () => puts.at(-1) };
}

function wrapper({ children }: { children: ReactNode }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

afterEach(() => {
  vi.unstubAllGlobals();
  const root = document.documentElement;
  root.removeAttribute("style");
  root.removeAttribute("data-look");
  root.classList.remove("light");
  localStorage.clear();
});

describe("Settings → Appearance", () => {
  it("starts on Paper, light, and switching to Classic saves the look (keeping the theme)", async () => {
    const server = fakePreferences({ theme: "light" });
    render(<AppearancePage />, { wrapper });
    expect(await screen.findByRole("radio", { name: /^Paper/ })).toBeChecked();
    expect(screen.getByRole("radio", { name: "Light" })).toBeChecked();

    await userEvent.click(screen.getByRole("radio", { name: /^Classic/ }));
    await waitFor(() =>
      expect(server.last()).toEqual({ theme: "light", look: { preset: "classic" } }),
    );
    // And the page takes it at once.
    await waitFor(() => expect(document.documentElement.dataset.look).toBe("classic"));
  });

  it("choosing a look puts its own accent, fonts and corners back", async () => {
    const server = fakePreferences({
      look: { preset: "paper", accent: "#1f5fa8", corners: "round", fontInterface: "inter" },
    });
    render(<AppearancePage />, { wrapper });
    await userEvent.click(await screen.findByRole("radio", { name: /^Classic/ }));
    await waitFor(() => expect(server.last()).toEqual({ look: { preset: "classic" } }));
  });

  it("takes a suggested accent, and 'the look's own' clears it", async () => {
    const server = fakePreferences({});
    render(<AppearancePage />, { wrapper });
    await userEvent.click(await screen.findByRole("button", { name: "#1f5fa8" }));
    await waitFor(() => expect(server.last()).toEqual({ look: { accent: "#1f5fa8" } }));
    expect(screen.getByRole("button", { name: "#1f5fa8" })).toHaveAttribute("aria-pressed", "true");

    await userEvent.click(screen.getByRole("button", { name: "Paper's own" }));
    await waitFor(() => expect(server.last()?.look).toEqual({}));
  });

  it("takes a typed colour, with or without the #, and refuses one that isn't", async () => {
    const server = fakePreferences({});
    render(<AppearancePage />, { wrapper });
    const box = await screen.findByLabelText("Your own colour");

    await userEvent.type(box, "teal{Enter}");
    expect(await screen.findByRole("alert")).toHaveTextContent("Use a colour like #c8391a");
    expect(server.puts).toHaveLength(0);

    await userEvent.clear(box);
    await userEvent.type(box, "2E8B57{Enter}");
    await waitFor(() => expect(server.last()).toEqual({ look: { accent: "#2e8b57" } }));
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("says when it had to adjust a colour to keep it readable", async () => {
    // Pale yellow: invisible on paper, so shown darker in the light theme.
    fakePreferences({ look: { accent: "#fff3a0" } });
    render(<AppearancePage />, { wrapper });
    expect(await screen.findByText(/darker in the light theme/)).toBeInTheDocument();
  });

  it("chooses a font for each slot", async () => {
    const server = fakePreferences({});
    render(<AppearancePage />, { wrapper });
    const user = userEvent.setup();
    const numbers = await screen.findByRole("combobox", { name: "Numbers" });
    expect(numbers).toHaveTextContent("Spline Sans Mono");
    await user.click(numbers);
    await user.click(await screen.findByRole("option", { name: "IBM Plex Mono" }));
    await waitFor(() => expect(server.last()).toEqual({ look: { fontNumbers: "ibm-plex-mono" } }));
  });

  it("chooses the corners and the theme", async () => {
    const server = fakePreferences({});
    render(<AppearancePage />, { wrapper });
    await userEvent.click(await screen.findByRole("radio", { name: "Round" }));
    await waitFor(() => expect(server.last()).toEqual({ look: { corners: "round" } }));
    await userEvent.click(screen.getByRole("radio", { name: "Match system" }));
    await waitFor(() =>
      expect(server.last()).toEqual({ look: { corners: "round" }, theme: "system" }),
    );
  });

  it("puts a look's defaults back with one button", async () => {
    const server = fakePreferences({
      look: { preset: "classic", accent: "#ec4899", corners: "sharp" },
    });
    render(<AppearancePage />, { wrapper });
    await userEvent.click(
      await screen.findByRole("button", {
        name: "Put back Classic's own accent, fonts and corners",
      }),
    );
    await waitFor(() => expect(server.last()).toEqual({ look: { preset: "classic" } }));
  });
});
