import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { ProgressBar } from "./progress";
import { RadioGroup, RadioOption } from "./radio-group";

describe("ProgressBar", () => {
  it("tells screen readers the percentage, kept between 0 and 100", () => {
    render(
      <>
        <ProgressBar value={0.3456} label="Progress" />
        <ProgressBar value={1.2} label="Over" />
        <ProgressBar value={-1} label="Under" />
      </>,
    );
    expect(screen.getByRole("progressbar", { name: "Progress" })).toHaveAttribute(
      "aria-valuenow",
      "34.6",
    );
    expect(screen.getByRole("progressbar", { name: "Over" })).toHaveAttribute(
      "aria-valuenow",
      "100",
    );
    expect(screen.getByRole("progressbar", { name: "Under" })).toHaveAttribute(
      "aria-valuenow",
      "0",
    );
  });
});

describe("RadioOption", () => {
  it("is chosen by clicking anywhere on the card", async () => {
    render(
      <RadioGroup defaultValue="keep" aria-label="Remove">
        <RadioOption value="keep" title="Remove torrent" />
        <RadioOption
          value="delete"
          danger
          title="Remove and delete files"
          description="Can't be undone."
        />
      </RadioGroup>,
    );
    await userEvent.click(screen.getByText("Can't be undone."));
    expect(screen.getByRole("radio", { name: /Remove and delete files/ })).toBeChecked();
    expect(screen.getByRole("radio", { name: /^Remove torrent/ })).not.toBeChecked();
  });
});
