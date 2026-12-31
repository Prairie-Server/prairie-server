import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ItemVideo, RequestMediaDetail } from "@/api/types";
import ExternalTitleContent from "./ExternalTitleContent";

vi.mock("embla-carousel-react", () => ({ default: () => [vi.fn(), undefined] }));
vi.mock("./DetailHero", () => ({ default: () => null }));
vi.mock("./components/RequestActionBar", () => ({ default: () => null }));
vi.mock("@/hooks/useWatchlistTitleToggle", () => ({
  useWatchlistTitleToggle: () => ({}),
}));

function renderTitle(videos?: ItemVideo[]) {
  const item = {
    tmdb_id: 42,
    media_type: "movie",
    title: "Example",
    videos,
  } as unknown as RequestMediaDetail;
  return render(
    <MemoryRouter>
      <ExternalTitleContent item={item} />
    </MemoryRouter>,
  );
}

describe("ExternalTitleContent trailers", () => {
  afterEach(cleanup);

  it("shows the title's trailers", () => {
    renderTitle([
      { kind: "trailer", site: "youtube", site_key: "abc", name: "Official Trailer" } as ItemVideo,
    ]);
    expect(screen.getAllByText("Official Trailer").length).toBeGreaterThan(0);
  });

  it("shows no trailers row for a title or an older server without any", () => {
    renderTitle();
    expect(screen.queryByText(/trailer/i)).toBeNull();
  });
});
