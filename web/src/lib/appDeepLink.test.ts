// @vitest-environment node

import { describe, expect, it } from "vitest";
import { buildDeviceDeepLink, buildInviteDeepLink, buildWatchPartyDeepLink } from "./appDeepLink";

describe("buildInviteDeepLink", () => {
  it("emits the prairie://invite contract the Android app registers", () => {
    expect(buildInviteDeepLink("https://prairie.example.test", "wIAUTS99-abc")).toBe(
      "prairie://invite?server=https%3A%2F%2Fprairie.example.test&token=wIAUTS99-abc",
    );
  });

  it("rejects unrepresentable origins", () => {
    expect(buildInviteDeepLink("not a url", "t")).toBeNull();
    expect(buildInviteDeepLink("ftp://prairie.example.net", "t")).toBeNull();
    expect(buildInviteDeepLink("https://user:pw@prairie.example.net", "t")).toBeNull();
  });
});

describe("buildWatchPartyDeepLink", () => {
  it("emits the prairie://watch-party contract the Apple app registers", () => {
    expect(buildWatchPartyDeepLink("https://prairie.example.net:8443", "a+b/c=")).toBe(
      "prairie://watch-party?server=https%3A%2F%2Fprairie.example.net%3A8443&token=a%2Bb%2Fc%3D",
    );
  });
});

describe("buildDeviceDeepLink", () => {
  it("emits the prairie://device contract both apps register", () => {
    expect(buildDeviceDeepLink("3f2a9d5e", "https://prairie.example.net:8443", "4821-7730")).toBe(
      "prairie://device?server=3f2a9d5e&url=https%3A%2F%2Fprairie.example.net%3A8443&code=48217730",
    );
  });
});
