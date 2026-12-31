// @vitest-environment node

import { describe, expect, it } from "vitest";
import {
  activeCatalogQueryMatchesLibrary,
  activeSectionQueryMatchesLibrary,
  isLibraryLayoutQueryKey,
} from "./queryInvalidation";

describe("activeCatalogQueryMatchesLibrary", () => {
  it("matches unscoped and same-library catalog queries", () => {
    expect(activeCatalogQueryMatchesLibrary(["catalog", "list", { library_id: 3 }], 3)).toBe(true);
    expect(activeCatalogQueryMatchesLibrary(["catalog", "list", {}], 3)).toBe(true);
    expect(activeCatalogQueryMatchesLibrary(["catalog", "list"], 3)).toBe(true);
  });

  it.each(["list", "letters", "count"])("skips another library's catalog %s query", (kind) => {
    expect(activeCatalogQueryMatchesLibrary(["catalog", kind, { library_id: 4 }], 3)).toBe(false);
  });

  it("matches everything when the event names no library", () => {
    expect(activeCatalogQueryMatchesLibrary(["catalog", "list", { library_id: 4 }])).toBe(true);
  });

  it("matches queries it cannot tie to a library", () => {
    expect(activeCatalogQueryMatchesLibrary("catalog", 3)).toBe(true);
    expect(activeCatalogQueryMatchesLibrary(["items", "list", { library_id: 4 }], 3)).toBe(true);
    expect(activeCatalogQueryMatchesLibrary(["catalog", "genres", { library_id: 4 }], 3)).toBe(
      true,
    );
  });
});

describe("activeSectionQueryMatchesLibrary", () => {
  it("matches same-library and non-library-scoped section queries", () => {
    expect(activeSectionQueryMatchesLibrary(["sections", "library", 3, "layout"], 3)).toBe(true);
    expect(activeSectionQueryMatchesLibrary(["sections", "admin", "home", undefined], 3)).toBe(
      true,
    );
  });

  it("skips another library's sections and every home section", () => {
    expect(activeSectionQueryMatchesLibrary(["sections", "library", 4, "layout"], 3)).toBe(false);
    expect(activeSectionQueryMatchesLibrary(["sections", "home", "layout"], 3)).toBe(false);
  });

  it("matches queries it cannot tie to a library", () => {
    expect(activeSectionQueryMatchesLibrary(["sections", "library"], 3)).toBe(true);
    expect(activeSectionQueryMatchesLibrary(["sections", "library", 4])).toBe(true);
    expect(activeSectionQueryMatchesLibrary("sections", 3)).toBe(true);
    expect(activeSectionQueryMatchesLibrary(["catalog", "home"], 3)).toBe(true);
  });
});

describe("isLibraryLayoutQueryKey", () => {
  it("recognizes only a library's section layout", () => {
    expect(isLibraryLayoutQueryKey(["sections", "library", 3, "layout"])).toBe(true);
    expect(isLibraryLayoutQueryKey(["sections", "library", 3, "items"])).toBe(false);
    expect(isLibraryLayoutQueryKey(["sections", "home", 3, "layout"])).toBe(false);
    expect(isLibraryLayoutQueryKey(["catalog", "library", 3, "layout"])).toBe(false);
  });
});
