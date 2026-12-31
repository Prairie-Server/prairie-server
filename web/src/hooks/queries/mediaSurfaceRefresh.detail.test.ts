import { MutationObserver, QueryClient } from "@tanstack/react-query";
import { describe, expect, it, vi } from "vitest";
import type { ItemDetail } from "@/api/types";
import { catalogKeys } from "./keys";
import { scheduleMediaSurfaceInvalidation, updateCatalogItemDetail } from "./mediaSurfaceRefresh";
import { PERSONAL_STATE_WRITE_KEY } from "./personalStateWrites";

describe("scheduleMediaSurfaceInvalidation", () => {
  it.each([{}, { skipItemQueries: true }])(
    "refreshes a list's cards when one item changes (%o)",
    async (options) => {
      const queryClient = new QueryClient();
      const cards = catalogKeys.itemCards("default", ["item-1", "item-2"]);
      const other = catalogKeys.itemDetail("item-3");
      queryClient.setQueryData(cards, {});
      queryClient.setQueryData(other, { content_id: "item-3" });
      scheduleMediaSurfaceInvalidation(queryClient, { itemId: "item-1", ...options });
      await vi.waitFor(() => expect(queryClient.getQueryState(cards)?.isInvalidated).toBe(true), {
        timeout: 5000,
      });
      expect(queryClient.getQueryState(other)?.isInvalidated).toBe(false);
    },
  );
});

describe("updateCatalogItemDetail", () => {
  const settled = () => new Promise((resolve) => setTimeout(resolve, 0));
  const cacheInvalidatedDetail = async (queryClient: QueryClient, itemId: string) => {
    const key = catalogKeys.itemDetail(itemId);
    queryClient.setQueryData(key, { content_id: itemId, tagline: "old" });
    // Another device's metadata save, while no page shows the item.
    await queryClient.invalidateQueries({ queryKey: key, exact: true });
    return key;
  };
  const favorite = (detail: ItemDetail) => ({
    ...detail,
    user_state: { played: false, is_favorite: true, in_watchlist: false },
  });

  it("refetches an invalidated detail it patched once every pending write settles", async () => {
    const queryClient = new QueryClient();
    const invalidatedKey = await cacheInvalidatedDetail(queryClient, "item-1");
    const otherKey = catalogKeys.itemDetail("item-2");
    queryClient.setQueryData(otherKey, { content_id: "item-2", tagline: "old" });
    const start = (options: { mutationKey?: readonly unknown[]; onMutate?: () => void }) => {
      let land!: () => void;
      const done = new MutationObserver(queryClient, {
        ...options,
        mutationFn: () => new Promise<void>((resolve) => (land = resolve)),
      }).mutate();
      return async () => {
        land();
        await done;
        await settled();
      };
    };
    // Two overlapping toggles on item-1, as from its card and its page, one on
    // item-2, and an unrelated write that must not hold the refetch back.
    const toggle = (itemId: string) =>
      start({
        mutationKey: PERSONAL_STATE_WRITE_KEY,
        onMutate: () => updateCatalogItemDetail(queryClient, itemId, favorite),
      });
    const landFirst = toggle("item-1");
    const landSecond = toggle("item-1");
    const landOther = toggle("item-2");
    start({});
    await settled();

    // Nothing may read item-1 while a write to it is pending...
    expect(queryClient.getQueryData<ItemDetail>(invalidatedKey)?.user_state?.is_favorite).toBe(
      true,
    );
    expect(queryClient.getQueryState(invalidatedKey)?.isInvalidated).toBe(false);
    await landFirst();
    expect(queryClient.getQueryState(invalidatedKey)?.isInvalidated).toBe(false);

    // ...and once the last one lands, its detail refetches.
    await landSecond();
    await landOther();
    expect(queryClient.getQueryState(invalidatedKey)?.isInvalidated).toBe(true);
    expect(queryClient.getQueryState(otherKey)?.isInvalidated).toBe(false);
  });
});
