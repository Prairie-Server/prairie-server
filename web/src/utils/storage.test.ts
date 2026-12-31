import { beforeEach, describe, expect, it } from "vitest";
import {
  STORAGE_SCHEMA_VERSION,
  adoptTabProfileSelection,
  appearanceCache,
  changedProfileEpoch,
  endProfileEpoch,
  ensureStorageSchema,
  hasTabProfileScope,
  homeBannerHint,
  homeOnNowHint,
  keepProfileChoiceIn,
  rereadProfileChoice,
  storage,
} from "./storage";

const KEYS = storage.KEYS;

type StorageName = "localStorage" | "sessionStorage";

function installMemoryStorage(name: StorageName = "localStorage") {
  const state = new Map<string, string>();
  Object.defineProperty(globalThis, name, {
    value: {
      get length() {
        return state.size;
      },
      getItem: (key: string) => state.get(key) ?? null,
      key: (index: number) => Array.from(state.keys())[index] ?? null,
      setItem: (key: string, value: string) => {
        state.set(key, value);
      },
      removeItem: (key: string) => {
        state.delete(key);
      },
      clear: () => {
        state.clear();
      },
    } satisfies Storage,
    configurable: true,
  });
  return state;
}

function installBlockedStorage(name: StorageName = "localStorage") {
  Object.defineProperty(globalThis, name, {
    value: {
      getItem: () => {
        throw new Error("blocked");
      },
      setItem: () => {
        throw new Error("blocked");
      },
      removeItem: () => {
        throw new Error("blocked");
      },
      clear: () => {},
      key: () => null,
      length: 0,
    } satisfies Storage,
    configurable: true,
  });
}

describe("appearance cache namespacing", () => {
  beforeEach(() => {
    installMemoryStorage();
  });

  it("keeps both accounts' values, so returning to the first still warm starts", () => {
    appearanceCache.set(KEYS.UI_TEXT_SCALE, "large", "1");
    expect(appearanceCache.get(KEYS.UI_TEXT_SCALE, "2")).toBeNull();
    appearanceCache.set(KEYS.UI_TEXT_SCALE, "x-large", "2");

    expect(appearanceCache.get(KEYS.UI_TEXT_SCALE, "1")).toBe("large");
    expect(appearanceCache.get(KEYS.UI_TEXT_SCALE, "2")).toBe("x-large");
  });

  it("routes a signed-out write into the last account's namespace without moving the pointer", () => {
    appearanceCache.set(KEYS.UI_TEXT_SCALE, "large", "1");
    appearanceCache.set(KEYS.UI_TEXT_SCALE, "default", null);

    // Reads and writes resolve their namespace the same way, so a change
    // made on the login screen is the one the next read sees. It lands in the
    // last account's cache, which is only a warm start: their server value
    // still wins once the settings request resolves.
    expect(storage.get(KEYS.UI_CACHE_OWNER)).toBe("1");
    expect(appearanceCache.get(KEYS.UI_TEXT_SCALE, null)).toBe("default");
    expect(appearanceCache.get(KEYS.UI_TEXT_SCALE, "1")).toBe("default");
    expect(appearanceCache.get(KEYS.UI_TEXT_SCALE, "2")).toBeNull();
  });

  it("drops only the requested owner's cached value", () => {
    appearanceCache.set(KEYS.UI_TEXT_SCALE, "cobalt-studio", "1");
    appearanceCache.set(KEYS.UI_TEXT_SCALE, "oxblood-noir", "2");

    appearanceCache.remove(KEYS.UI_TEXT_SCALE, "1");

    expect(appearanceCache.get(KEYS.UI_TEXT_SCALE, "1")).toBeNull();
    expect(appearanceCache.get(KEYS.UI_TEXT_SCALE, "2")).toBe("oxblood-noir");
  });
});

describe("ensureStorageSchema", () => {
  beforeEach(() => {
    installMemoryStorage();
  });

  it("writes the schema version when missing", () => {
    expect(ensureStorageSchema()).toBe(STORAGE_SCHEMA_VERSION);
    expect(localStorage.getItem("prairie-storage-schema-version")).toBe(
      String(STORAGE_SCHEMA_VERSION),
    );
  });

  it("survives repeated calls without rewriting session keys", () => {
    storage.set(KEYS.REFRESH_TOKEN, "keep-me");
    ensureStorageSchema();
    ensureStorageSchema();
    expect(storage.get(KEYS.REFRESH_TOKEN)).toBe("keep-me");
  });

  it("rewrites malformed schema-version markers", () => {
    for (const bad of ["1junk", "1.5", "NaN", "-1"]) {
      localStorage.setItem("prairie-storage-schema-version", bad);
      expect(ensureStorageSchema()).toBe(STORAGE_SCHEMA_VERSION);
      expect(localStorage.getItem("prairie-storage-schema-version")).toBe(
        String(STORAGE_SCHEMA_VERSION),
      );
    }
  });

  it("returns the schema version when localStorage is unavailable", () => {
    installBlockedStorage();

    expect(ensureStorageSchema()).toBe(STORAGE_SCHEMA_VERSION);
  });
});

describe("storage get/set/remove", () => {
  beforeEach(() => {
    installMemoryStorage();
  });

  it("round-trips values", () => {
    expect(storage.get(KEYS.VOLUME)).toBeNull();
    storage.set(KEYS.VOLUME, "0.5");
    expect(storage.get(KEYS.VOLUME)).toBe("0.5");
    storage.remove(KEYS.VOLUME);
    expect(storage.get(KEYS.VOLUME)).toBeNull();
  });

  it("swallows localStorage failures", () => {
    installBlockedStorage();

    expect(storage.get(KEYS.UI_TEXT_SCALE)).toBeNull();
    expect(() => storage.set(KEYS.UI_TEXT_SCALE, "dark")).not.toThrow();
    expect(() => storage.remove(KEYS.UI_TEXT_SCALE)).not.toThrow();
  });
});

describe("profile choice", () => {
  const EPOCH = "prairie-profile-epoch";
  const TAB_PREFIX = "prairie-tab-profile:";

  /** A tab that has never been open: the browser's localStorage, no sessionStorage. */
  function openNewTab() {
    installMemoryStorage("sessionStorage");
    rereadProfileChoice();
  }

  function choose(id: string, proof?: string) {
    storage.set(KEYS.PROFILE_ID, id);
    if (proof !== undefined) storage.set(KEYS.PROFILE_TOKEN, proof);
  }

  const chosen = () => ({
    id: storage.get(KEYS.PROFILE_ID),
    proof: storage.get(KEYS.PROFILE_TOKEN),
  });

  const remembered = () => ({
    id: localStorage.getItem(KEYS.PROFILE_ID),
    proof: localStorage.getItem(KEYS.PROFILE_TOKEN),
  });

  beforeEach(() => {
    installMemoryStorage();
    openNewTab();
  });

  describe("in a browser that remembers the profile", () => {
    it("opens a new tab on the profile chosen in the last one", () => {
      choose("p1", "proof-1");
      expect(hasTabProfileScope()).toBe(false);
      expect(remembered()).toEqual({ id: "p1", proof: "proof-1" });

      openNewTab();
      expect(chosen()).toEqual({ id: "p1", proof: "proof-1" });
    });

    it("keeps an open tab on its profile when another tab picks a different one", () => {
      choose("p1");
      localStorage.setItem(KEYS.PROFILE_ID, "p2");

      expect(chosen().id).toBe("p1");
      rereadProfileChoice();
      expect(chosen().id).toBe("p1");
    });

    it("never stores a PIN proof beside a profile picked in another tab", () => {
      choose("p1");
      localStorage.setItem(KEYS.PROFILE_ID, "p2");

      storage.set(KEYS.PROFILE_TOKEN, "proof-1");

      expect(chosen()).toEqual({ id: "p1", proof: "proof-1" });
      expect(remembered()).toEqual({ id: "p2", proof: null });
    });

    it("forgets the remembered profile only while it is still this tab's", () => {
      choose("p1");
      storage.remove(KEYS.PROFILE_ID);
      expect(remembered().id).toBeNull();

      choose("p1");
      localStorage.setItem(KEYS.PROFILE_ID, "p2");
      storage.remove(KEYS.PROFILE_ID);
      expect(chosen().id).toBeNull();
      expect(remembered().id).toBe("p2");
    });

    it("locks a PIN profile again when a closed tab returns after another was picked", () => {
      choose("p1", "proof-1");
      localStorage.setItem(KEYS.PROFILE_ID, "p2");

      rereadProfileChoice();

      expect(chosen()).toEqual({ id: null, proof: null });
    });

    it("prefers the remembered proof for the same profile, and its own when none is remembered", () => {
      choose("p1", "proof-1");
      localStorage.setItem(KEYS.PROFILE_TOKEN, "proof-2");
      rereadProfileChoice();
      expect(chosen()).toEqual({ id: "p1", proof: "proof-2" });

      localStorage.removeItem(KEYS.PROFILE_TOKEN);
      rereadProfileChoice();
      expect(chosen()).toEqual({ id: "p1", proof: "proof-2" });
    });
  });

  describe("in a browser that asks who is watching", () => {
    beforeEach(() => {
      localStorage.setItem(KEYS.PROFILE_LAUNCH, "ask");
    });

    it("keeps the choice in the tab, over a reload but not in new tabs", () => {
      choose("p1", "proof-1");
      expect(hasTabProfileScope()).toBe(true);
      expect(remembered()).toEqual({ id: null, proof: null });

      rereadProfileChoice();
      expect(chosen()).toEqual({ id: "p1", proof: "proof-1" });

      openNewTab();
      expect(chosen()).toEqual({ id: null, proof: null });
    });

    it("fixes the scope for the life of the tab", () => {
      expect(hasTabProfileScope()).toBe(true);
      localStorage.removeItem(KEYS.PROFILE_LAUNCH);
      expect(hasTabProfileScope()).toBe(true);

      openNewTab();
      expect(hasTabProfileScope()).toBe(false);
    });

    it("makes the tab's choice the remembered one on a switch back", () => {
      localStorage.setItem(KEYS.CURRENT_PROFILE, "stale");
      choose("p1", "proof-1");

      adoptTabProfileSelection();

      expect(hasTabProfileScope()).toBe(false);
      expect(remembered()).toEqual({ id: "p1", proof: "proof-1" });
      expect(localStorage.getItem(KEYS.CURRENT_PROFILE)).toBeNull();
    });

    it("leaves the remembered profile alone when the tab has none", () => {
      localStorage.setItem(KEYS.PROFILE_ID, "p2");

      adoptTabProfileSelection();

      expect(hasTabProfileScope()).toBe(false);
      expect(remembered().id).toBe("p2");
    });

    it("does not remember its profile in a session another tab started", () => {
      choose("p1");
      localStorage.setItem(EPOCH, "next");

      adoptTabProfileSelection();

      expect(remembered().id).toBeNull();
    });
  });

  it("has nothing to adopt in a tab that already shares its choice", () => {
    choose("p1");
    localStorage.setItem(KEYS.PROFILE_ID, "p2");

    adoptTabProfileSelection();

    expect(remembered().id).toBe("p2");
  });

  describe("after another tab started a new session", () => {
    it("reports the new epoch and stops writing to the stored choice", () => {
      choose("p1");
      expect(changedProfileEpoch()).toBeNull();

      localStorage.setItem(EPOCH, "next");
      expect(changedProfileEpoch()).toBe("next");

      storage.set(KEYS.PROFILE_TOKEN, "proof-1");
      expect(chosen()).toEqual({ id: "p1", proof: "proof-1" });
      expect(remembered().proof).toBeNull();
      expect(sessionStorage.getItem(`${TAB_PREFIX}${KEYS.PROFILE_TOKEN}`)).toBeNull();
    });

    it("can carry its choice into that epoch, over a reload", () => {
      choose("p1", "proof-1");
      localStorage.setItem(EPOCH, "next");

      keepProfileChoiceIn("next");

      expect(changedProfileEpoch()).toBeNull();
      rereadProfileChoice();
      expect(chosen()).toEqual({ id: "p1", proof: "proof-1" });
    });

    it("drops its own choice on a reload and takes the remembered profile", () => {
      choose("p1");
      localStorage.setItem(EPOCH, "next");
      localStorage.setItem(KEYS.PROFILE_ID, "p2");

      rereadProfileChoice();

      expect(chosen()).toEqual({ id: "p2", proof: null });
    });

    it("does not take a profile whose PIN was entered in the other tab", () => {
      choose("p1");
      localStorage.setItem(EPOCH, "next");
      localStorage.setItem(KEYS.PROFILE_ID, "p2");
      localStorage.setItem(KEYS.PROFILE_TOKEN, "proof-2");

      rereadProfileChoice();

      expect(chosen()).toEqual({ id: null, proof: null });
    });
  });

  it("ends the epoch by forgetting the choice everywhere", () => {
    choose("p1", "proof-1");

    endProfileEpoch();

    expect(remembered()).toEqual({ id: null, proof: null });
    expect(localStorage.getItem(EPOCH)).toBeTruthy();
    expect(chosen()).toEqual({ id: null, proof: null });
    expect(changedProfileEpoch()).toBeNull();
  });

  it("falls back to the remembered profile when sessionStorage is unavailable", () => {
    installBlockedStorage("sessionStorage");
    rereadProfileChoice();

    choose("p1");
    expect(chosen().id).toBe("p1");
    storage.remove(KEYS.PROFILE_ID);
    expect(chosen().id).toBeNull();
  });
});

describe("homeBannerHint", () => {
  beforeEach(() => {
    installMemoryStorage();
  });

  it("remembers per profile whether Home showed a banner", () => {
    homeBannerHint.set("p1", true);
    expect(homeBannerHint.get("p1")).toBe(true);
    expect(homeBannerHint.get("p2")).toBe(false);

    homeBannerHint.set("p1", false);
    expect(homeBannerHint.get("p1")).toBe(false);
  });

  it("records nothing without a profile", () => {
    homeBannerHint.set(null, true);
    expect(localStorage.length).toBe(0);
    expect(homeBannerHint.get(null)).toBe(false);
  });
});

describe("homeOnNowHint", () => {
  const KEY = "prairie-home-on-now:p1";
  const top = { id: "live", after: null };
  const below = { id: "sports", after: "continue" };

  beforeEach(() => {
    installMemoryStorage();
  });

  it("keeps only each row's place", () => {
    const drawn = { ...top, title: "On Now" };
    homeOnNowHint.set("p1", [drawn, below]);

    expect(homeOnNowHint.get("p1")).toEqual([top, below]);
    expect(homeOnNowHint.get("p2")).toEqual([]);

    homeOnNowHint.set("p1", []);
    expect(localStorage.getItem(KEY)).toBeNull();
  });

  it("records nothing without a profile", () => {
    homeOnNowHint.set(null, [top]);
    expect(localStorage.length).toBe(0);
    expect(homeOnNowHint.get(null)).toEqual([]);
  });

  it.each([
    ["malformed JSON", "{", []],
    ["a value that is not a list", '{"id":"live"}', []],
    [
      "entries of another shape",
      JSON.stringify([null, { id: 1, after: null }, { id: "x", after: 2 }, { id: "y" }, below]),
      [below],
    ],
  ])("reads %s safely", (_name, stored, want) => {
    localStorage.setItem(KEY, stored);
    expect(homeOnNowHint.get("p1")).toEqual(want);
  });

  it("forgets removed rows and moves the others", () => {
    homeOnNowHint.set("p1", [top, below]);

    homeOnNowHint.keepOnly("p1", [
      { id: "sports", after: "new-place" },
      { id: "never-held", after: null },
    ]);

    expect(homeOnNowHint.get("p1")).toEqual([{ id: "sports", after: "new-place" }]);
  });

  it("holds a row's place while it has cards", () => {
    homeOnNowHint.note("p1", top, true);
    homeOnNowHint.note("p1", { ...top, after: "moved" }, true);
    expect(homeOnNowHint.get("p1")).toEqual([{ id: "live", after: "moved" }]);

    homeOnNowHint.note("p1", top, false);
    expect(homeOnNowHint.get("p1")).toEqual([]);
  });
});
