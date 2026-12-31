// @vitest-environment node

import { describe, expect, it } from "vitest";

import { hasPinnedJellyfinWebInstalled } from "./jellyfinCompat";

type JellyfinWebInstallStatus = Parameters<typeof hasPinnedJellyfinWebInstalled>[0];

function status(overrides: Partial<NonNullable<JellyfinWebInstallStatus>> = {}) {
  return {
    pinned_version: "10.11.6",
    installed_version: "10.11.6",
    ...overrides,
  } satisfies NonNullable<JellyfinWebInstallStatus>;
}

describe("jellyfinCompat helpers", () => {
  it("detects when the installed Web UI matches the pinned version", () => {
    expect(hasPinnedJellyfinWebInstalled(status())).toBe(true);
    expect(
      hasPinnedJellyfinWebInstalled(
        status({ installed_version: " v10.11.6 ", pinned_version: "V10.11.6" }),
      ),
    ).toBe(true);
  });

  it("does not treat missing or outdated installs as the pinned version", () => {
    expect(hasPinnedJellyfinWebInstalled(status({ installed_version: "" }))).toBe(false);
    expect(hasPinnedJellyfinWebInstalled(status({ installed_version: "10.11.5" }))).toBe(false);
    expect(hasPinnedJellyfinWebInstalled(null)).toBe(false);
  });

  it("is false while the status is unknown or no version is pinned", () => {
    expect(hasPinnedJellyfinWebInstalled(undefined)).toBe(false);
    expect(hasPinnedJellyfinWebInstalled(status({ pinned_version: " " }))).toBe(false);
    expect(
      hasPinnedJellyfinWebInstalled(status({ installed_version: "", pinned_version: "" })),
    ).toBe(false);
  });

  it("copes with versions the server left out", () => {
    expect(hasPinnedJellyfinWebInstalled({} as JellyfinWebInstallStatus)).toBe(false);
  });
});
