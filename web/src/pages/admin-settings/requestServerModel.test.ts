import { describe, expect, it } from "vitest";
import type { AutoscanConnection } from "@/api/types";

import { reusableAutoscanConnections } from "./requestServerModel";

function connection(overrides: Partial<AutoscanConnection>): AutoscanConnection {
  return {
    id: "radarr",
    name: "Radarr",
    kind: "radarr",
    base_url: "http://radarr.test:7878",
    has_api_key: true,
    ...overrides,
  };
}

describe("reusableAutoscanConnections", () => {
  it("keeps connections with their own address and key", () => {
    const usable = connection({});
    expect(
      reusableAutoscanConnections([
        usable,
        connection({ id: "no-key", has_api_key: false }),
        connection({ id: "no-address", base_url: undefined }),
        connection({ id: "blank-address", base_url: "  " }),
        connection({ id: "linked", request_integration_id: "request-server" }),
      ]),
    ).toEqual([usable]);
  });
});
