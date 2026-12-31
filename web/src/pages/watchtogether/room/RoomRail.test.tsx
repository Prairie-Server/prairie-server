// @vitest-environment jsdom

import { render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";

const asked = vi.hoisted(() => [] as string[][]);
vi.mock("@/hooks/queries/catalogRead", async (original) => ({
  ...(await original<object>()),
  useCatalogItemCards: (ids: string[]) => {
    asked.push(ids);
    return { data: { m1: { content_id: "m1", type: "movie", title: "Heat" } } };
  },
}));

import type { ActivityEntry } from "../hooks/useActivityFeed";
import { RoomRail } from "./RoomRail";

it("names the item of the latest entry in the phone preview", () => {
  const entries: ActivityEntry[] = [
    { id: "2", at: 2, kind: "started", who: "Ana", contentId: "m1" },
    { id: "1", at: 1, kind: "joined", who: "Ana" },
  ];
  render(<RoomRail room={null} entries={entries} now={2} />);
  // The feed's own tab is closed, so this is the preview.
  expect(screen.getByText("Heat")).toBeInTheDocument();
  expect(asked.at(-1)).toEqual(["m1"]);
});
