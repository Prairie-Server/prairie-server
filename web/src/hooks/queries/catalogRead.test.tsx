// @vitest-environment jsdom

import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { useCatalogItemCards } from "./catalogRead";

const v2 = vi.hoisted(() => vi.fn());
vi.mock("@/api/v2/request", () => ({ v2 }));

function wrapper({ children }: { children: ReactNode }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

/** The ids of each batch request sent. */
const sent = () => v2.mock.calls.map(([, options]) => options.body.ids as string[]);

describe("useCatalogItemCards", () => {
  beforeEach(() => {
    v2.mockReset();
    v2.mockImplementation(async (_operation: string, { body }: { body: { ids: string[] } }) => ({
      items: body.ids
        .filter((id) => id !== "hidden")
        .map((id) => ({
          content_id: id,
          type: "movie",
          title: `Title ${id}`,
          series_backdrop_url: "https://images.example.test/series.jpg",
        })),
    }));
  });

  it("carries the series backdrop an episode is shown with", async () => {
    const { result } = renderHook(() => useCatalogItemCards(["a"]), { wrapper });
    await waitFor(() =>
      expect(result.current.data?.a?.series_backdrop_url).toBe(
        "https://images.example.test/series.jpg",
      ),
    );
  });

  it("reads several items in one request, asking for a repeated one once", async () => {
    const { result } = renderHook(() => useCatalogItemCards(["b", "a", "b", "hidden"]), {
      wrapper,
    });
    await waitFor(() => expect(result.current.data?.a?.title).toBe("Title a"));
    expect(result.current.data?.b?.title).toBe("Title b");
    expect(result.current.data?.hidden).toBeUndefined();
    expect(sent()).toEqual([["a", "b", "hidden"]]);
  });

  it("splits a long list at the 100 items one request takes", async () => {
    const ids = Array.from({ length: 150 }, (_, index) => `id-${index}`);
    const { result } = renderHook(() => useCatalogItemCards(ids), { wrapper });
    await waitFor(() => expect(Object.keys(result.current.data ?? {})).toHaveLength(150));
    expect(sent().map((chunk) => chunk.length)).toEqual([100, 50]);
  });

  it("reads nothing for an empty list or while turned off", () => {
    renderHook(() => useCatalogItemCards([]), { wrapper });
    renderHook(() => useCatalogItemCards(["a"], { enabled: false }), { wrapper });
    expect(v2).not.toHaveBeenCalled();
  });
});
