import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ItemVideo } from "@/api/types";
import TrailerModal from "./TrailerModal";

const v2 = vi.hoisted(() => vi.fn());
vi.mock("@/api/v2/request", () => ({ v2 }));

const trailer: ItemVideo = {
  kind: "trailer",
  site: "YouTube",
  site_key: "abc123",
  name: "Official Trailer",
  is_official: true,
};

function open(video: ItemVideo, contentId?: string) {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <TrailerModal video={video} contentId={contentId} onOpenChange={() => {}} />
    </QueryClientProvider>,
  );
}

const embed = () => screen.queryByTitle("Official Trailer");
const player = () => document.querySelector("video");

afterEach(() => {
  cleanup();
  v2.mockReset();
});

describe("TrailerModal", () => {
  it("plays the downloaded copy", async () => {
    v2.mockResolvedValue({ url: "/api/v2/catalog/items/m1/videos/abc123/file?token=t" });
    open({ ...trailer, downloaded: true }, "m1");

    await waitFor(() => expect(player()).not.toBeNull());
    expect(player()?.getAttribute("src")).toContain("/videos/abc123/file?token=t");
    expect(embed()).toBeNull();
    expect(v2.mock.calls[0]?.[1]).toMatchObject({ path: { id: "m1", site_key: "abc123" } });
  });

  it("streams from YouTube when the server refuses the copy", async () => {
    v2.mockRejectedValue(new Error("not found"));
    open({ ...trailer, downloaded: true }, "m1");

    await waitFor(() => expect(embed()).not.toBeNull());
    expect(player()).toBeNull();
  });

  it("streams from YouTube when the copy fails to play", async () => {
    v2.mockResolvedValue({ url: "/file" });
    open({ ...trailer, downloaded: true }, "m1");

    await waitFor(() => expect(player()).not.toBeNull());
    fireEvent.error(player()!);
    expect(embed()).not.toBeNull();
  });

  it("streams a video that isn't downloaded, or has no library title", () => {
    open(trailer, "m1");
    expect(embed()).not.toBeNull();
    cleanup();
    open({ ...trailer, downloaded: true });
    expect(embed()).not.toBeNull();
    expect(v2).not.toHaveBeenCalled();
  });
});
