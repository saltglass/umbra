import { describe, expect, it } from "vitest";
import { bytes, dash, eta, percent, ratio, shortDate, speed } from "./format";

describe("format", () => {
  it("writes sizes as the design does", () => {
    expect(bytes(0)).toBe("0 B");
    expect(bytes(999)).toBe("999 B");
    expect(bytes(860 * 1024)).toBe("860 KB");
    expect(bytes(2.4 * 1024 ** 3)).toBe("2.4 GB");
    expect(bytes(31 * 1024 ** 3)).toBe("31.0 GB");
    expect(bytes(734 * 1024 ** 2)).toBe("734 MB");
    expect(bytes(999.96 * 1024)).toBe("1.0 MB");
    expect(bytes(undefined)).toBe(dash);
  });
  it("writes speeds, with a dash for nothing", () => {
    expect(speed(8.4 * 1024 ** 2)).toBe("8.4 MB/s");
    expect(speed(0)).toBe(dash);
    expect(speed(0, "0 B/s")).toBe("0 B/s");
  });
  it("writes ETAs short", () => {
    expect(eta(30)).toBe("30s");
    expect(eta(41 * 60)).toBe("41m");
    expect(eta(2 * 3600 + 5 * 60)).toBe("2h 05m");
    expect(eta(3 * 86400 + 4 * 3600)).toBe("3d 4h");
    expect(eta(undefined)).toBe(dash);
  });
  it("writes ratios and percentages", () => {
    expect(ratio(2.414)).toBe("2.41");
    expect(percent(0.999)).toBe("99%");
    expect(percent(1)).toBe("100%");
  });
  it("writes dates relative to today", () => {
    const now = new Date(2026, 9, 29, 15, 0);
    expect(shortDate(new Date(2026, 9, 29, 9, 12).toISOString(), now)).toMatch(/^Today 9[:.]12/);
    expect(shortDate(new Date(2026, 9, 28, 23, 0).toISOString(), now)).toBe("Yesterday");
    expect(shortDate(new Date(2026, 9, 26).toISOString(), now)).toMatch(/26/);
    expect(shortDate(new Date(2025, 9, 26).toISOString(), now)).toMatch(/2025/);
    expect(shortDate(undefined, now)).toBe(dash);
  });
});
