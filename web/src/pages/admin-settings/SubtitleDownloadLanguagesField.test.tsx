import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";

import { SubtitleDownloadLanguagesField } from "./SubtitleDownloadLanguagesField";

window.HTMLElement.prototype.hasPointerCapture ??= () => false;
window.HTMLElement.prototype.setPointerCapture ??= () => {};
window.HTMLElement.prototype.releasePointerCapture ??= () => {};
window.HTMLElement.prototype.scrollIntoView ??= () => {};

function Form({ onValue }: { onValue: (value: string) => void }) {
  const [value, setValue] = useState("en");
  return (
    <SubtitleDownloadLanguagesField
      value={value}
      onChange={(next) => {
        setValue(next);
        onValue(next);
      }}
    />
  );
}

describe("SubtitleDownloadLanguagesField", () => {
  it("saves the chosen languages sorted", async () => {
    const onValue = vi.fn();
    render(<Form onValue={onValue} />);

    await userEvent.click(screen.getByRole("combobox"));
    await userEvent.click(await screen.findByRole("option", { name: "Dutch" }));
    expect(onValue).toHaveBeenLastCalledWith("en,nl");
    await userEvent.click(screen.getByRole("option", { name: "Danish" }));
    expect(onValue).toHaveBeenLastCalledWith("da,en,nl");
    await userEvent.click(screen.getByRole("option", { name: "English" }));
    expect(onValue).toHaveBeenLastCalledWith("da,nl");
  });

  it("can't be changed when the environment sets it", () => {
    render(<SubtitleDownloadLanguagesField value="en" onChange={vi.fn()} managedByEnv="X" />);
    expect(screen.getByRole("combobox")).toBeDisabled();
  });
});
