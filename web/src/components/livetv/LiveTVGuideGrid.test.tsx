// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { LiveTVChannel, LiveTVProgram } from "@/api/types";
import { LiveTVGuideGrid } from "./LiveTVGuideGrid";

const now = new Date("2026-01-01T12:30:00Z");

function renderGrid(encrypted: boolean) {
  const channel = {
    id: "ch",
    number: "104.1",
    callsign: "TEST",
    name: "Test",
    enabled: true,
    encrypted,
  } as LiveTVChannel;
  const program = {
    id: "p",
    channel_id: "ch",
    title: "News",
    start: "2026-01-01T12:00:00Z",
    stop: "2026-01-01T13:00:00Z",
  } as LiveTVProgram;
  render(
    <LiveTVGuideGrid
      channels={[channel]}
      programs={[program]}
      selectedChannelId={null}
      now={now}
      onSelectChannel={vi.fn()}
      onWatch={vi.fn()}
      onRecord={vi.fn()}
    />,
  );
}

describe("LiveTVGuideGrid", () => {
  afterEach(cleanup);

  it("offers watch and record on an open channel", () => {
    renderGrid(false);
    expect(screen.queryByText("Encrypted")).toBeNull();
    expect(screen.getByRole("button", { name: /watch/i })).toBeTruthy();
    expect(screen.getByRole("button", { name: /record/i })).toBeTruthy();
  });

  it("labels an encrypted channel and offers neither", () => {
    renderGrid(true);
    expect(screen.getByText("Encrypted")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /watch/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /record/i })).toBeNull();
  });
});
