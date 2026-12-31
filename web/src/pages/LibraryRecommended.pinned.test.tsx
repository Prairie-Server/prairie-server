// @vitest-environment jsdom

import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

const collection = vi.hoisted(() => ({
  enabled: [] as boolean[],
  data: undefined as { items: { content_id: string }[]; has_more: boolean } | undefined,
}));

vi.mock("@/hooks/queries/libraryCollections", async (original) => ({
  ...(await original<object>()),
  useLibraryCollectionItems: (_library: number, _id: string, options: { enabled: boolean }) => {
    collection.enabled.push(options.enabled);
    return { data: collection.data, isPending: !collection.data };
  },
}));
vi.mock("@/hooks/useOverlayPrefs", () => ({ useOverlayPrefs: () => ({}) }));
vi.mock("@/hooks/useUICustomization", () => ({
  useUICustomization: () => ({ cardPresentation: { poster_size: "medium" } }),
}));
vi.mock("@/components/MediaCarousel", () => ({
  default: ({ title }: { title: string }) => <h2>{title}</h2>,
}));

import { PinnedCollectionCarousel } from "./LibraryRecommended";

let report: ((near: boolean) => void) | undefined;

beforeEach(() => {
  collection.enabled = [];
  report = undefined;
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      callback: IntersectionObserverCallback;
      constructor(callback: IntersectionObserverCallback) {
        this.callback = callback;
      }
      observe() {
        report = (near) =>
          this.callback(
            [{ isIntersecting: near } as IntersectionObserverEntry],
            this as unknown as IntersectionObserver,
          );
      }
      disconnect() {}
    },
  );
});
afterEach(() => vi.unstubAllGlobals());

it("still loads near the screen when its last answer was empty", () => {
  collection.data = { items: [], has_more: false };
  render(<PinnedCollectionCarousel libraryId={1} collectionId="c1" name="Favourites" />);
  expect(screen.queryByText("Favourites")).not.toBeInTheDocument();
  expect(collection.enabled.at(-1)).toBe(false);

  act(() => report?.(true));
  expect(collection.enabled.at(-1)).toBe(true);
});
