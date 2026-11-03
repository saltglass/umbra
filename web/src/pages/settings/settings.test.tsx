import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { Toaster } from "sonner";
import { afterEach, describe, expect, it, vi } from "vitest";
import { NotificationsPage } from "./NotificationsPage";
import { SeedingPage } from "./SeedingPage";
import { dayWords, SpeedPage } from "./SpeedPage";
import { VpnPage } from "./VpnPage";

type Call = { key: string; body: unknown };

/** Answers API calls from a table keyed by "METHOD /path", and records them. */
function fakeServer(routes: Record<string, (body: unknown) => { status: number; body?: unknown }>) {
  const calls: Call[] = [];
  vi.stubGlobal("fetch", async (req: Request) => {
    const url = new URL(req.url);
    const key = `${req.method} ${url.pathname.replace(/^\/api\/v1/, "")}`;
    const text = await req.text();
    const body = text ? JSON.parse(text) : undefined;
    calls.push({ key, body });
    const reply = routes[key]?.(body) ?? { status: 404, body: { code: "x", message: "no" } };
    return new Response(reply.body === undefined ? null : JSON.stringify(reply.body), {
      status: reply.status,
      headers: { "Content-Type": "application/json" },
    });
  });
  return calls;
}

function wrapper({ children }: { children: ReactNode }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return (
    <QueryClientProvider client={qc}>
      {children}
      <Toaster />
    </QueryClientProvider>
  );
}

const speed = {
  downloadLimitKBs: 0,
  uploadLimitKBs: 0,
  slowMode: false,
  slowDownloadKBs: 5120,
  slowUploadKBs: 1024,
  slowModeSchedule: { enabled: true, days: [1, 2, 3, 4, 5], from: "08:00", to: "23:00" },
};

afterEach(() => vi.unstubAllGlobals());

describe("the schedule's summary", () => {
  it("names the days the way a person would", () => {
    expect(dayWords([1, 2, 3, 4, 5])).toBe("Monday to Friday");
    expect(dayWords([6, 0])).toBe("Saturday and Sunday");
    expect(dayWords([1, 3, 5])).toBe("Monday, Wednesday and Friday");
    expect(dayWords([0, 1, 2, 3, 4, 5, 6])).toBe("every day");
    expect(dayWords([2])).toBe("Tuesday");
  });
});

describe("Settings → Speed", () => {
  it("shows limits in MB/s and saves them in KB/s, empty meaning no limit", async () => {
    const calls = fakeServer({
      "GET /settings/speed": () => ({ status: 200, body: speed }),
      "PUT /settings/speed": (b) => ({ status: 200, body: b }),
    });
    render(<SpeedPage />, { wrapper });
    const slowDown = await screen.findByLabelText("Slow-mode download limit");
    await waitFor(() => expect(slowDown).toHaveValue("5"));
    expect(screen.getByLabelText("Download limit")).toHaveValue("");
    expect(screen.getByText(/Monday to Friday, 08:00–23:00/)).toBeInTheDocument();

    const user = userEvent.setup();
    await user.type(screen.getByLabelText("Download limit"), "30{Enter}");
    await waitFor(() => expect(calls.some((c) => c.key === "PUT /settings/speed")).toBe(true));
    const put = calls.find((c) => c.key === "PUT /settings/speed")?.body as typeof speed;
    expect(put.downloadLimitKBs).toBe(30 * 1024);
    expect(put.slowDownloadKBs).toBe(5120); // the rest of the group is sent unchanged
    expect(await screen.findByText("Saved.")).toBeInTheDocument();
  });

  it("shows the server's reason under a refused field", async () => {
    fakeServer({
      "GET /settings/speed": () => ({ status: 200, body: speed }),
      "PUT /settings/speed": () => ({
        status: 422,
        body: {
          code: "invalid",
          message: "Check the fields",
          fields: { uploadLimitKBs: "Too high." },
        },
      }),
    });
    render(<SpeedPage />, { wrapper });
    const up = await screen.findByLabelText("Upload limit");
    const user = userEvent.setup();
    await user.type(up, "99999{Enter}");
    expect(await screen.findByText("Too high.")).toBeInTheDocument();
    expect(up).toHaveValue("99999"); // what was typed stays, to fix
    expect(up).toHaveAttribute("aria-invalid", "true");
  });
});

describe("Settings → VPN", () => {
  it("offers Start without VPN only while torrents are held", async () => {
    const calls = fakeServer({
      "GET /vpn": () => ({ status: 200, body: { state: "held", configured: false } }),
      "POST /vpn/start-without": () => ({ status: 204 }),
    });
    render(<VpnPage />, { wrapper });
    const start = await screen.findByRole("button", { name: "Start without VPN" });
    await userEvent.setup().click(start);
    await waitFor(() => expect(calls.some((c) => c.key === "POST /vpn/start-without")).toBe(true));
  });

  it("shows the tunnel's addresses, and no Start without VPN while connected", async () => {
    fakeServer({
      "GET /vpn": () => ({
        status: 200,
        body: {
          state: "connected",
          configured: true,
          endpoint: "vpn.example.net:51820",
          publicKey: "PUBKEY=",
          vpnIp: "198.51.100.7",
          realIp: "203.0.113.9",
          since: new Date(Date.now() - 3_600_000).toISOString(),
          lastHandshake: new Date().toISOString(),
        },
      }),
    });
    render(<VpnPage />, { wrapper });
    expect(await screen.findByText("Connected")).toBeInTheDocument();
    expect(screen.getByText("198.51.100.7")).toBeInTheDocument();
    expect(screen.getByText("vpn.example.net:51820")).toBeInTheDocument();
    expect(screen.getByText(/Tunnel up for 1 hour/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Start without VPN" })).toBeNull();
  });

  it("saves the port the VPN forwards, says why one is refused, and empty turns it off", async () => {
    let port: number | undefined;
    const calls = fakeServer({
      "GET /vpn": () => ({
        status: 200,
        body: { state: "connected", configured: true, forwardedPort: port },
      }),
      "PUT /vpn/port-forwarding": (body) => {
        const p = (body as { port: number }).port;
        if (p !== 0 && p < 1024) {
          return {
            status: 422,
            body: { code: "invalid", message: "Invalid", fields: { port: "From 1024 to 65535." } },
          };
        }
        port = p || undefined;
        return { status: 204 };
      },
    });
    render(<VpnPage />, { wrapper });
    const user = userEvent.setup();
    const box = await screen.findByLabelText("Forwarded port");
    expect(box).toHaveValue("");

    await user.type(box, "80{Enter}");
    expect(await screen.findByText("From 1024 to 65535.")).toBeInTheDocument();

    await user.clear(box);
    await user.type(box, "41234{Enter}");
    expect(
      await screen.findByText(/No incoming connections yet on port 41234/),
    ).toBeInTheDocument();

    await user.clear(box);
    await user.type(box, "{Enter}");
    await waitFor(() =>
      expect(calls.filter((c) => c.key === "PUT /vpn/port-forwarding").map((c) => c.body)).toEqual([
        { port: 80 },
        { port: 41234 },
        { port: 0 },
      ]),
    );
  });

  it("shows why an uploaded config was refused", async () => {
    fakeServer({
      "GET /vpn": () => ({ status: 200, body: { state: "none", configured: false } }),
      "PUT /vpn/config": () => ({
        status: 422,
        body: {
          code: "invalid",
          message: "Check the fields",
          fields: { config: "There's no [Peer] section." },
        },
      }),
    });
    const { container } = render(<VpnPage />, { wrapper });
    await screen.findByText("No VPN");
    const input = container.querySelector('input[type="file"]') as HTMLInputElement;
    await userEvent
      .setup()
      .upload(input, new File(["[Interface]\n"], "wg.conf", { type: "text/plain" }));
    expect(await screen.findByText("There's no [Peer] section.")).toBeInTheDocument();
  });
});

describe("Settings → Seeding", () => {
  it("saves goals, seeding time in hours, empty meaning no goal", async () => {
    const calls = fakeServer({
      "GET /settings/seeding": () => ({
        status: 200,
        body: { ratio: 2, seedingMinutes: 10080, inactiveMinutes: null },
      }),
      "PUT /settings/seeding": (b) => ({ status: 200, body: b }),
    });
    render(<SeedingPage />, { wrapper });
    const ratio = await screen.findByLabelText("Seed ratio");
    await waitFor(() => expect(ratio).toHaveValue("2"));
    expect(screen.getByLabelText("Seeding time")).toHaveValue("168");
    expect(screen.getByLabelText("Inactive for")).toHaveValue("");

    const user = userEvent.setup();
    await user.clear(ratio);
    await user.type(ratio, "{Enter}");
    await waitFor(() => expect(calls.some((c) => c.key === "PUT /settings/seeding")).toBe(true));
    const put = calls.find((c) => c.key === "PUT /settings/seeding")?.body as Record<
      string,
      unknown
    >;
    expect(put.ratio).toBeNull();
    expect(put.seedingMinutes).toBe(10080);

    await user.type(screen.getByLabelText("Inactive for"), "30{Enter}");
    await waitFor(() =>
      expect(calls.filter((c) => c.key === "PUT /settings/seeding").at(-1)?.body).toMatchObject({
        inactiveMinutes: 30,
      }),
    );
  });
});

describe("Settings → Notifications", () => {
  const stored = {
    enabled: false,
    host: "",
    port: 587,
    security: "starttls",
    username: "",
    passwordSet: false,
    from: "umbra@example.com",
    to: "dan@example.com",
    onFinished: true,
    onError: true,
    onVpn: true,
    onLowDisk: true,
  };

  it("saves what was just typed before the test email, and shows the mail server's answer", async () => {
    let saved: Record<string, unknown> = { ...stored };
    let refuse = false;
    const calls = fakeServer({
      "GET /settings/notifications": () => ({ status: 200, body: saved }),
      "PUT /settings/notifications": (b) => {
        const { password, ...rest } = b as Record<string, unknown>;
        saved = {
          ...rest,
          passwordSet: password === undefined ? saved.passwordSet : password !== "",
        };
        return { status: 200, body: saved };
      },
      "POST /settings/notifications/test": () =>
        refuse
          ? {
              status: 502,
              body: {
                code: "mail_failed",
                message: "Not sent: the mail server refused the username or password.",
              },
            }
          : { status: 204 },
    });
    render(<NotificationsPage />, { wrapper });
    const user = userEvent.setup();
    const host = await screen.findByLabelText("Server");
    await user.type(host, "smtp.example.com");
    await user.type(screen.getByLabelText("Password"), "the-mail-password");
    // Clicking Send leaves the box: it's saved, and the test uses it.
    await user.click(screen.getByRole("button", { name: "Send a test email" }));
    expect(await screen.findByText(/Sent to dan@example.com/)).toBeInTheDocument();
    const test = calls.find((c) => c.key === "POST /settings/notifications/test")?.body as Record<
      string,
      unknown
    >;
    expect(test.host).toBe("smtp.example.com");
    expect(test).not.toHaveProperty("passwordSet");
    // The password was saved, and isn't shown again.
    expect(
      calls.some((c) => (c.body as Record<string, unknown>)?.password === "the-mail-password"),
    ).toBe(true);
    expect(screen.getByLabelText("Password")).toHaveValue("");
    expect(
      await screen.findByText("Stored, encrypted. Type a new one to replace it."),
    ).toBeInTheDocument();

    refuse = true;
    await user.click(screen.getByRole("button", { name: "Send a test email" }));
    expect(
      await screen.findByText("Not sent: the mail server refused the username or password."),
    ).toBeInTheDocument();
  });

  it("says what's missing when turned on too soon", async () => {
    fakeServer({
      "GET /settings/notifications": () => ({ status: 200, body: { ...stored, from: "", to: "" } }),
      "PUT /settings/notifications": () => ({
        status: 422,
        body: {
          code: "invalid",
          message: "Some fields need attention.",
          fields: { host: "Enter your mail service's server, like smtp.example.com." },
        },
      }),
    });
    render(<NotificationsPage />, { wrapper });
    const user = userEvent.setup();
    await user.click(await screen.findByLabelText("Send emails"));
    expect(
      await screen.findByText("Enter your mail service's server, like smtp.example.com."),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send a test email" })).toBeDisabled();
  });
});
