// @vitest-environment node

import { describe, expect, it } from "vitest";

import type { DisplayQueryDefinition } from "@/api/types";
import {
  COLLECTION_MEDIA_FILTER_OPTIONS,
  COLLECTION_WATCH_FILTER_OPTIONS,
  displayFiltersToQueryDefinition,
  queryDefinitionToDisplayFilters,
} from "./collectionDisplayFilters";

describe("displayFiltersToQueryDefinition", () => {
  it("returns undefined when both presets are all", () => {
    expect(displayFiltersToQueryDefinition("all", "all")).toBeUndefined();
  });

  it("builds a single AND group with a watched=true rule for the watched preset", () => {
    expect(displayFiltersToQueryDefinition("watched", "all")).toEqual({
      match: "all",
      groups: [{ match: "all", rules: [{ field: "watched", op: "is", value: true }] }],
    });
  });

  it("builds a type rule for the media preset", () => {
    expect(displayFiltersToQueryDefinition("all", "movie")).toEqual({
      match: "all",
      groups: [{ match: "all", rules: [{ field: "type", op: "is", value: "movie" }] }],
    });
    expect(displayFiltersToQueryDefinition("all", "series")).toEqual({
      match: "all",
      groups: [{ match: "all", rules: [{ field: "type", op: "is", value: "series" }] }],
    });
  });

  it("places both rules in one group when both presets are set", () => {
    expect(displayFiltersToQueryDefinition("unwatched", "series")).toEqual({
      match: "all",
      groups: [
        {
          match: "all",
          rules: [
            { field: "watched", op: "is", value: false },
            { field: "type", op: "is", value: "series" },
          ],
        },
      ],
    });
  });
});

describe("queryDefinitionToDisplayFilters", () => {
  it("defaults to all/all for undefined and null fragments", () => {
    expect(queryDefinitionToDisplayFilters(undefined)).toEqual({ watch: "all", media: "all" });
    expect(queryDefinitionToDisplayFilters(null)).toEqual({ watch: "all", media: "all" });
  });

  it("defaults to all/all for a fragment with no recognized rules", () => {
    const def: DisplayQueryDefinition = {
      match: "all",
      groups: [{ match: "all", rules: [{ field: "genre", op: "is", value: "horror" }] }],
    };
    expect(queryDefinitionToDisplayFilters(def)).toEqual({ watch: "all", media: "all" });
  });

  it("reads watched=true / watched=false back to presets", () => {
    const watched: DisplayQueryDefinition = {
      match: "all",
      groups: [{ match: "all", rules: [{ field: "watched", op: "is", value: true }] }],
    };
    expect(queryDefinitionToDisplayFilters(watched).watch).toBe("watched");

    const unwatched: DisplayQueryDefinition = {
      match: "all",
      groups: [{ match: "all", rules: [{ field: "watched", op: "is", value: false }] }],
    };
    expect(queryDefinitionToDisplayFilters(unwatched).watch).toBe("unwatched");
  });

  it("reads rules in arbitrary order and across multiple groups", () => {
    const def: DisplayQueryDefinition = {
      match: "all",
      groups: [
        {
          match: "all",
          rules: [
            { field: "type", op: "is", value: "series" },
            { field: "genre", op: "is", value: "drama" },
            { field: "watched", op: "is", value: false },
          ],
        },
      ],
    };
    expect(queryDefinitionToDisplayFilters(def)).toEqual({ watch: "unwatched", media: "series" });
  });

  it("tolerates a group with a missing rules array", () => {
    const def = {
      match: "all",
      groups: [{ match: "all" }],
    } as unknown as DisplayQueryDefinition;
    expect(queryDefinitionToDisplayFilters(def)).toEqual({ watch: "all", media: "all" });
  });

  it("tolerates null groups and a null rules array", () => {
    expect(queryDefinitionToDisplayFilters({ groups: null })).toEqual({
      watch: "all",
      media: "all",
    });
    expect(
      queryDefinitionToDisplayFilters({
        groups: [null, { rules: null }, { rules: [{ field: "type", op: "is", value: "movie" }] }],
      }),
    ).toEqual({ watch: "all", media: "movie" });
  });

  it("ignores rules whose operator or value the presets cannot express", () => {
    const def = {
      match: "all",
      groups: [
        {
          match: "all",
          rules: [
            { field: "watched", op: "is_not", value: true },
            { field: "watched", op: "is", value: "yes" },
            { field: "type", op: "is_not", value: "movie" },
            { field: "type", op: "is", value: "audiobook" },
          ],
        },
      ],
    } as unknown as DisplayQueryDefinition;
    expect(queryDefinitionToDisplayFilters(def)).toEqual({ watch: "all", media: "all" });
  });

  it("round trips every combination the pickers offer", () => {
    for (const { value: watch } of COLLECTION_WATCH_FILTER_OPTIONS) {
      for (const { value: media } of COLLECTION_MEDIA_FILTER_OPTIONS) {
        const def = displayFiltersToQueryDefinition(watch, media);
        expect(queryDefinitionToDisplayFilters(def)).toEqual({ watch, media });
      }
    }
  });
});

describe("filter options", () => {
  it("labels every option in the picker's order", () => {
    expect(COLLECTION_WATCH_FILTER_OPTIONS.map(({ value, label }) => [value, label])).toEqual([
      ["all", "All"],
      ["unwatched", "Unwatched"],
      ["watched", "Watched"],
    ]);
    expect(COLLECTION_MEDIA_FILTER_OPTIONS.map(({ value, label }) => [value, label])).toEqual([
      ["all", "All"],
      ["movie", "Movies"],
      ["series", "Shows"],
    ]);
  });
});
