import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { BackupPage } from "./BackupPage";

function wrapper({ children }: { children: ReactNode }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

afterEach(() => vi.unstubAllGlobals());

describe("System → Backup", () => {
  it("saves the backup under the name the server gives it", async () => {
    vi.stubGlobal(
      "fetch",
      async () =>
        new Response(new Blob(["backup"]), {
          status: 200,
          headers: {
            "Content-Type": "application/gzip",
            "Content-Disposition": 'attachment; filename="umbra-backup-2026-11-01-120000.tar.gz"',
          },
        }),
    );
    const made = vi.fn(() => "blob:backup");
    // jsdom has no object URLs.
    URL.createObjectURL = made;
    URL.revokeObjectURL = vi.fn();
    const clicked = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    render(<BackupPage />, { wrapper });
    await userEvent.setup().click(screen.getByRole("button", { name: "Download" }));
    expect(
      await screen.findByText("Saved as umbra-backup-2026-11-01-120000.tar.gz."),
    ).toBeInTheDocument();
    expect(made).toHaveBeenCalledOnce();
    expect(clicked).toHaveBeenCalledOnce();
    expect((clicked.mock.contexts[0] as HTMLAnchorElement).download).toBe(
      "umbra-backup-2026-11-01-120000.tar.gz",
    );
    clicked.mockRestore();
  });

  it("says why there's no backup", async () => {
    vi.stubGlobal(
      "fetch",
      async () =>
        new Response(
          JSON.stringify({
            code: "account_needed",
            message:
              "A backup holds the accounts and settings: sign in with your account to download one.",
          }),
          { status: 403, headers: { "Content-Type": "application/json" } },
        ),
    );
    render(<BackupPage />, { wrapper });
    await userEvent.setup().click(screen.getByRole("button", { name: "Download" }));
    expect(
      await screen.findByText(/sign in with your account to download one/),
    ).toBeInTheDocument();
  });
});
