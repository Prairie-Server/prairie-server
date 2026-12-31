import { describe, expect, it } from "vitest";

import { adminUserLogin, adminUserMatches, adminUserName } from "./adminUserName";

const named = {
  username: "laura01",
  email: "l@example.com",
  primary_profile: { id: "p1", name: "Laura" },
};
const unnamed = { username: "bob02", email: "b@example.com" };

describe("adminUserName", () => {
  it("shows the primary profile's name, with the username beside it", () => {
    expect(adminUserName(named)).toBe("Laura");
    expect(adminUserLogin(named)).toBe("laura01");
  });

  it("shows the username alone when there is no profile", () => {
    expect(adminUserName(unnamed)).toBe("bob02");
    expect(adminUserLogin(unnamed)).toBeUndefined();
  });

  it("does not repeat a username that only differs in case", () => {
    const user = { username: "laura", primary_profile: { id: "p1", name: "Laura" } };
    expect(adminUserLogin(user)).toBeUndefined();
  });

  it("matches the name, the username and the email", () => {
    expect(adminUserMatches({ ...named, primary_profile: { id: "p1", name: "Lola" } }, "lol")).toBe(
      true,
    );
    expect(adminUserMatches(named, "ra01")).toBe(true);
    expect(adminUserMatches(named, "example")).toBe(true);
    expect(adminUserMatches(named, "bob")).toBe(false);
  });
});
