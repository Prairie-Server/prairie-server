import { describe, it, expect, vi, beforeEach } from "vitest";
import {
  fetchRecipeCatalog,
  findMatchingPreset,
  matchRecipePreset,
  presetLabel,
  presetShortText,
  previewSection,
  type GalleryPreset,
  type RecipeDefinition,
} from "./recipes";

function respondWith(body: unknown) {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(JSON.stringify(body), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }),
  );
}

function preset(overrides: Partial<GalleryPreset> = {}): GalleryPreset {
  return {
    key: "today",
    display_name: "Trending Today",
    icon: "flame",
    description_short: "What people watch today",
    default_params: {},
    ...overrides,
  };
}

function recipe(presets: GalleryPreset[]): RecipeDefinition {
  return {
    type: "tmdb_trending",
    category: "discovery",
    presets,
    avoid_duplicates: true,
    supports_rotation: false,
    admin_only: false,
  };
}

beforeEach(() => {
  vi.spyOn(globalThis, "fetch").mockReset();
});

describe("recipes API client", () => {
  it("previewSection uses v2 and adapts preview IDs and artwork for cards", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(
        JSON.stringify({
          items: [
            {
              content_id: "movie:example",
              type: "movie",
              title: "Example",
              genres: [],
              keywords: [],
              poster_url: "https://example.test/poster",
            },
          ],
          total_count: 1,
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    );

    const config = { library_ids: [7], match: "all", groups: [] };
    const res = await previewSection({
      section_type: "recently_added",
      config,
      item_limit: 10,
      library_id: 7,
      library_ids: [7, 8],
    });
    const call = vi.mocked(globalThis.fetch).mock.calls[0]!;
    expect(call[0]).toBe("/api/v2/admin/sections/preview");
    expect(call[1]?.method).toBe("POST");
    expect(JSON.parse(String(call[1]?.body))).toEqual({
      section_type: "recently_added",
      config,
      item_limit: 10,
      library_id: "7",
      library_ids: ["7", "8"],
    });
    expect(res).toEqual({
      items: [
        {
          content_id: "movie:example",
          title: "Example",
          poster_path: "https://example.test/poster",
        },
      ],
      total_count: 1,
    });
  });

  it("previewSection returns a collections row's cards", async () => {
    const card = {
      id: "col-1",
      source: "library",
      title: "Heist films",
      poster_url: "https://example.test/collection",
      poster_thumbhash: "abc",
    };
    respondWith({ items: [], total_count: 1, collections: [{ ...card, item_count: 12 }] });

    const res = await previewSection({ section_type: "collections", config: {} });

    const body = JSON.parse(String(vi.mocked(globalThis.fetch).mock.calls[0]![1]?.body));
    expect(body).toEqual({ section_type: "collections", config: {} });
    expect(res).toEqual({ items: [], total_count: 1, collections: [card] });
  });

  it("previewSection leaves out an empty collections list", async () => {
    respondWith({ items: [], total_count: 0, collections: [] });

    const res = await previewSection({ section_type: "collections", config: {} });

    expect(res).toEqual({ items: [], total_count: 0 });
  });

  it("fetchRecipeCatalog groups recipes by category and drops empty optional texts", async () => {
    const full = preset({
      description_long: "The long text",
      display_name_key: "name.key",
      description_short_key: "short.key",
      description_long_key: "long.key",
      default_params: { window: "day" },
    });
    const bare = preset({ key: "week", default_params: { window: "week" } });
    const discovery = recipe([full, bare]);
    const mood = { ...recipe([]), type: "mood_mix", category: "mood" as const, admin_only: true };
    respondWith({
      categories: [
        {
          category: "discovery",
          recipes: [{ ...discovery, presets: [full, { ...bare, description_long: "" }] }],
        },
        { category: "mood", recipes: [mood] },
      ],
    });

    const catalog = await fetchRecipeCatalog();

    expect(vi.mocked(globalThis.fetch).mock.calls[0]![0]).toBe("/api/v2/sections/recipes");
    expect(catalog).toEqual({ categories: { discovery: [discovery], mood: [mood] } });
    expect(catalog.categories.discovery![0]!.presets[1]).not.toHaveProperty("description_long");
  });
});

describe("matchRecipePreset", () => {
  const any = preset({ key: "any" });
  const day = preset({ key: "day", default_params: { window: "day" } });
  const dayTv = preset({ key: "day-tv", default_params: { window: "day", media: ["tv"] } });

  it("prefers the preset that matches the most params", () => {
    const def = recipe([any, dayTv, day]);
    expect(findMatchingPreset(def, { window: "day", media: ["tv"], limit: 5 })).toBe(dayTv);
    expect(findMatchingPreset(def, { window: "day", media: ["movie"] })).toBe(day);
    expect(findMatchingPreset(def, { window: "week" })).toBe(any);
  });

  it("falls back to the first preset when the config matches none", () => {
    const def = recipe([day, dayTv]);
    expect(findMatchingPreset(def, { window: "week" })).toBeUndefined();
    expect(matchRecipePreset(def, { window: "week" })).toBe(day);
    expect(matchRecipePreset(def, undefined)).toBe(day);
    expect(matchRecipePreset(def, { window: "day", media: ["tv"] })).toBe(dayTv);
    expect(matchRecipePreset(recipe([]), {})).toBeUndefined();
  });

  it("treats a preset without params as matching any config", () => {
    const noParams = { ...any, default_params: undefined } as unknown as GalleryPreset;
    expect(findMatchingPreset(recipe([noParams]), undefined)).toBe(noParams);
  });
});

describe("preset texts", () => {
  it("shows the server's English text without a usable catalog key", () => {
    expect(presetLabel(preset())).toBe("Trending Today");
    expect(presetShortText(preset())).toBe("What people watch today");
    const unknown = preset({
      display_name_key: "no.such.key",
      description_short_key: "no.such.key",
    });
    expect(presetLabel(unknown)).toBe("Trending Today");
    expect(presetShortText(unknown)).toBe("What people watch today");
  });
});
