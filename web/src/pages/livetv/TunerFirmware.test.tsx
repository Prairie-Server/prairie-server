import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { LiveTVTuner } from "@/api/types";

const install = vi.fn();

vi.mock("@/hooks/queries/useLiveTV", () => ({
  useInstallLiveTVTunerFirmware: () => ({ mutate: install, isPending: false }),
}));

import { TunerFirmwareButton } from "./TunerFirmware";

function tuner(overrides: Partial<LiveTVTuner> = {}): LiveTVTuner {
  return {
    id: "t1",
    type: "hdhomerun",
    device_id: "1234ABCD",
    discover_url: "",
    base_url: "",
    model: "HDFX-4K",
    firmware: "20250101",
    firmware_update: "",
    tuner_count: 4,
    status: "ready",
    channel_count: 12,
    last_error: "",
    transcode_codecs: [],
    ...overrides,
  };
}

describe("TunerFirmwareButton", () => {
  beforeEach(() => {
    install.mockReset();
  });

  it("renders nothing when the tuner is up to date", () => {
    const { container } = render(<TunerFirmwareButton tuner={tuner()} />);
    expect(container).toBeEmptyDOMElement();
  });

  it("installs only after the admin confirms", () => {
    render(<TunerFirmwareButton tuner={tuner({ firmware_update: "20250202" })} />);
    fireEvent.click(screen.getByRole("button", { name: "Update firmware" }));
    expect(install).not.toHaveBeenCalled();
    expect(screen.getByRole("alertdialog")).toHaveTextContent("20250202");
    fireEvent.click(screen.getByRole("button", { name: "Update firmware" }));
    expect(install).toHaveBeenCalledWith("t1");
  });

  it("is disabled while the tuner is updating", () => {
    render(
      <TunerFirmwareButton tuner={tuner({ firmware_update: "20250202", status: "updating" })} />,
    );
    expect(screen.getByRole("button", { name: "Updating firmware…" })).toBeDisabled();
  });
});
