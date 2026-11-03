import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, renderHook, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Logo } from "@/components/Logo";
import { useVersion, versionLabel } from "./system";

afterEach(() => vi.unstubAllGlobals());

describe("the version under the logo", () => {
  it("shows each kind of build's version as it is, giving a bare release its v", () => {
    expect(versionLabel("v0.1.0")).toBe("v0.1.0");
    expect(versionLabel("0.1.0")).toBe("v0.1.0");
    expect(versionLabel("v0.1.0-3-g7c71f35-dirty")).toBe("v0.1.0-3-g7c71f35-dirty");
    expect(versionLabel("08e5c64")).toBe("08e5c64");
    expect(versionLabel("dev")).toBe("dev");
  });

  it("comes from the server's status", async () => {
    vi.stubGlobal("fetch", async (req: Request) =>
      new URL(req.url).pathname === "/api/v1/system/status"
        ? Response.json({ version: "v0.1.0", startedAt: "2026-11-03T12:00:00Z" })
        : new Response(null, { status: 404 }),
    );
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={qc}>{children}</QueryClientProvider>
    );
    const { result } = renderHook(() => useVersion(), { wrapper });
    expect(result.current).toBeUndefined();
    await waitFor(() => expect(result.current).toBe("v0.1.0"));
  });

  it("is drawn under the name, and not at all until it's known", () => {
    const { rerender } = render(<Logo />);
    expect(screen.getByText("Umbra")).toBeInTheDocument();
    expect(screen.queryByText("v0.1.0")).toBeNull();
    rerender(<Logo note="v0.1.0" />);
    expect(screen.getByText("v0.1.0")).toBeInTheDocument();
  });
});
