// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import LiveTV from "./LiveTV";

const lineup = vi.hoisted(() => ({
  current: { data: undefined as unknown, isLoading: false },
}));

vi.mock("@/hooks/queries/useLiveTV", () => ({
  useLiveTVChannels: () => lineup.current,
  useLiveTVGuide: () => ({ data: { programs: [] }, isLoading: false }),
  useLiveTVRecordings: () => ({ data: [], isLoading: false }),
  useScheduleLiveTVRecording: () => ({ mutate: vi.fn(), isPending: false }),
  useCancelLiveTVRecording: () => ({ mutate: vi.fn(), isPending: false }),
}));

const channel = (encrypted: boolean) => ({
  id: "ch",
  number: "104.1",
  callsign: "TEST",
  name: "Test",
  enabled: true,
  encrypted,
});

function openDeepLink() {
  render(
    <MemoryRouter initialEntries={["/livetv?channel=ch&watch=1&tab=channels"]}>
      <Routes>
        <Route path="/livetv" element={<LiveTV />} />
        <Route path="*" element={<p>player</p>} />
      </Routes>
    </MemoryRouter>,
  );
}

describe("LiveTV watch deep link", () => {
  beforeEach(() => {
    lineup.current = { data: undefined, isLoading: false };
  });
  afterEach(cleanup);

  it("opens the player for a channel that can be watched", () => {
    lineup.current = { data: [channel(false)], isLoading: false };
    openDeepLink();
    expect(screen.getByText("player")).toBeTruthy();
  });

  it("stays on the page for an encrypted channel, with Watch disabled", () => {
    lineup.current = { data: [channel(true)], isLoading: false };
    openDeepLink();
    expect(screen.queryByText("player")).toBeNull();
    expect(screen.getByRole("button", { name: "Watch" })).toHaveProperty("disabled", true);
    expect(screen.getByText("Encrypted")).toBeTruthy();
  });

  it("waits for the lineup before opening the player", () => {
    lineup.current = { data: undefined, isLoading: true };
    openDeepLink();
    expect(screen.queryByText("player")).toBeNull();
  });
});
