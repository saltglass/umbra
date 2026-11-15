import { describe, expect, it } from "vitest";
import {
  connected,
  countAll,
  noteOf,
  removeWording,
  spaceLine,
  statusOf,
  swarmTotal,
  type Torrent,
} from "./torrents";

const wait = { need: 12.3 * 1024 ** 3, free: 8 * 1024 ** 3, keep: 5 * 1024 ** 3, others: 0 };
const waiting = {
  hash: "a".repeat(40),
  name: "Made.Up.Film",
  state: "waitingForSpace",
  progress: 0.2,
  category: "",
  tags: [],
  spaceWait: wait,
} as unknown as Torrent;

describe("a download waiting for disk space", () => {
  it("says what it needs in a line", () => {
    expect(spaceLine(waiting)).toBe("Needs 12.3 GB; 8.0 GB free, 5.0 GB kept free");
    expect(spaceLine({ ...waiting, spaceWait: { ...wait, others: 2 * 1024 ** 3 } })).toBe(
      "Needs 12.3 GB; 8.0 GB free, 5.0 GB kept free and 2.0 GB for other downloads",
    );
    expect(spaceLine({ ...waiting, state: "queued" })).toBeUndefined();
  });

  it("counts as queued", () => {
    expect(statusOf(waiting)).toBe("queued");
    expect(countAll([waiting]).status.queued).toBe(1);
  });
});

describe("a torrent whose files have gone", () => {
  const gone = {
    ...waiting,
    state: "missingFiles",
    progress: 1,
    error: "The files aren't in /downloads any more: they were moved or deleted outside Umbra.",
  } as Torrent;

  it("says so in amber, not as a red error", () => {
    expect(noteOf(gone)).toEqual({ text: gone.error, tone: "text-warn" });
    expect(noteOf({ ...gone, state: "error", error: "Disk full" })).toEqual({
      text: "Disk full",
      tone: "text-bad",
    });
  });

  it("counts under Errors, where someone would look for it", () => {
    expect(statusOf(gone)).toBe("errors");
  });
});

describe("the Peers tab's number", () => {
  it("counts the seeds too", () => {
    // Found in the local test: a download connected to 17 seeds and no one
    // else showed "Peers 0" over a list of 17.
    expect(connected({ ...waiting, seeds: 17, peers: 0 })).toBe(17);
    expect(connected({ ...waiting, seeds: 3, peers: 2 })).toBe(5);
  });
});

describe("the swarm's total beside the connected count", () => {
  it("shows when the trackers counted at least as many", () => {
    expect(swarmTotal(7, 12)).toBe(12);
    expect(swarmTotal(7, 7)).toBe(7);
    expect(swarmTotal(0, 0)).toBe(0);
  });

  it("is left out when it's lower", () => {
    // Found in the local test: seeding to 7 peers found through the DHT
    // read "7 of 0", as the tracker gave no counts.
    expect(swarmTotal(7, 0)).toBeUndefined();
    expect(swarmTotal(7, 3)).toBeUndefined();
  });
});

describe("the Remove dialog's words", () => {
  const download = { ...waiting, state: "seeding" } as Torrent;
  const own = { ...download, madeFromOwnFiles: true } as Torrent;

  it("speaks of downloads when none was made from the person's files", () => {
    expect(removeWording([download, { ...download, madeFromOwnFiles: false }]).delete).toBe(
      "Also deletes the downloaded data from disk. This can’t be undone.",
    );
  });

  it("says they're original files, not downloads, when a torrent was made from them", () => {
    expect(removeWording([own])).toEqual({
      keep: "Stops sharing and removes it from Umbra. Your original files stay where they are.",
      delete:
        "Also deletes the files from disk. These are your original files, not a download. This can’t be undone.",
    });
    expect(removeWording([own, own]).delete).toBe(
      "Also deletes the files from disk. These are your original files, not downloads. This can’t be undone.",
    );
  });

  it("counts them among others", () => {
    expect(removeWording([own, download, own]).delete).toBe(
      "Also deletes the files from disk. 2 of these were made from your own files: those are your originals, not downloads. This can’t be undone.",
    );
  });
});
