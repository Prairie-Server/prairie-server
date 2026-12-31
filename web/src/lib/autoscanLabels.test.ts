// @vitest-environment node

import { describe, expect, it } from "vitest";

import { buildPluginDisplayNames, pluginDisplayNameKey } from "./autoscanLabels";

describe("buildPluginDisplayNames", () => {
  it("keys each display name by plugin and capability", () => {
    const names = buildPluginDisplayNames([
      { plugin_id: "arr", capability_id: "sonarr", display_name: "Sonarr" },
      { plugin_id: "arr", capability_id: "radarr", display_name: "Radarr" },
    ]);

    expect(names.size).toBe(2);
    expect(names.get(pluginDisplayNameKey("arr", "sonarr"))).toBe("Sonarr");
    expect(names.get("arr:radarr")).toBe("Radarr");
    expect(names.get("arr:lidarr")).toBeUndefined();
  });

  it("keeps the last name when a capability is listed twice", () => {
    const names = buildPluginDisplayNames([
      { plugin_id: "arr", capability_id: "sonarr", display_name: "Old" },
      { plugin_id: "arr", capability_id: "sonarr", display_name: "New" },
    ]);

    expect([...names]).toEqual([["arr:sonarr", "New"]]);
  });

  it("returns an empty map when no sources are available", () => {
    expect(buildPluginDisplayNames([]).size).toBe(0);
  });
});
