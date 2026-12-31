// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { v2Problem } from "@/api/v2/problems.test-support";
import { PasskeysSection } from "./PasskeysSection";
import { TwoStepSection } from "./TwoStepSection";

const request = vi.hoisted(() => vi.fn());
const auth = vi.hoisted(() => ({ isImpersonating: false }));
vi.mock("@/api/v2/request", async (original) => ({
  ...(await original<typeof import("@/api/v2/request")>()),
  v2: request,
}));
vi.mock("@/hooks/useAuth", () => ({ useOptionalAuth: () => auth }));
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const PASSKEY = {
  id: "9",
  name: "Laptop",
  created_at: "2026-01-02T03:04:05Z",
  last_used_at: null as string | null,
  usable: true,
};
let state: Record<string, unknown>;
let answers: Record<string, () => unknown>;

function refused(member: string) {
  const error = v2Problem(422, "validation_failed", "The request is invalid.");
  error.problem.errors = [{ location: `body.${member}`, detail: "is wrong" }] as never;
  return error;
}

function show(section: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}>{section}</QueryClientProvider>);
}

const button = (name: string) => screen.findByRole("button", { name });
const press = async (name: string) => fireEvent.click(await button(name));
const fill = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const sent = (operation: string) =>
  request.mock.calls.filter(([op]) => op === operation).map(([, options]) => options.body);

function stubPasskeys(create: () => Promise<unknown>) {
  vi.stubGlobal("PublicKeyCredential", {
    parseCreationOptionsFromJSON: (options: unknown) => options,
    parseRequestOptionsFromJSON: (options: unknown) => options,
  });
  Object.defineProperty(navigator, "credentials", { configurable: true, value: { create } });
}

beforeEach(() => {
  auth.isImpersonating = false;
  state = {
    state: "available",
    revision: "r",
    allowed: true,
    totp_available: true,
    passkeys_available: true,
    two_step_on: false,
    two_step_since: null,
    recovery_codes_left: 0,
    passkeys: [],
  };
  answers = {
    "GET /api/v2/account/second-factors": () => state,
    "POST /api/v2/account/second-factors/totp": () => ({
      secret: "JBSWY3DP",
      uri: "otpauth://totp/Prairie:alex?secret=JBSWY3DP",
    }),
    "POST /api/v2/account/second-factors/totp/confirm": () => ({ codes: ["code-one", "code-two"] }),
    "POST /api/v2/account/passkeys/options": () => ({ challenge: "c-1", options: {} }),
  };
  request.mockImplementation(async (operation: string) => answers[operation]?.());
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  Reflect.deleteProperty(navigator, "credentials");
  request.mockReset();
});

it("sets up two-step sign-in and holds the recovery codes until they are saved", async () => {
  show(<TwoStepSection />);
  await press("Set up");
  fill("Current password", "correct horse");
  await press("Continue");
  expect(await screen.findByText("JBSWY3DP")).toBeTruthy();
  fill("Code from the app", "123 456");
  await press("Turn on");

  const codes = await screen.findByRole("dialog", { name: "Save your recovery codes" });
  expect(within(codes).getByText("code-one")).toBeTruthy();
  expect(sent("POST /api/v2/account/second-factors/totp/confirm")).toEqual([{ code: "123456" }]);
  // They are shown once: Escape must not lose them.
  fireEvent.keyDown(codes, { key: "Escape" });
  expect(screen.getByText("code-two")).toBeTruthy();
  await press("I saved them");
  await waitFor(() => expect(screen.queryByText("code-one")).toBeNull());
});

it("keeps the password dialog open when the password is wrong", async () => {
  answers["POST /api/v2/account/second-factors/totp"] = () => {
    throw refused("current_password");
  };
  show(<TwoStepSection />);
  await press("Set up");
  fill("Current password", "wrong");
  await press("Continue");
  expect((await screen.findByRole("alert")).textContent).toBe("Current password is incorrect.");
  expect(screen.getByLabelText<HTMLInputElement>("Current password").value).toBe("");
});

it("says when the code from the app is wrong", async () => {
  answers["POST /api/v2/account/second-factors/totp/confirm"] = () => {
    throw refused("code");
  };
  show(<TwoStepSection />);
  await press("Set up");
  fill("Current password", "correct horse");
  await press("Continue");
  await screen.findByText("JBSWY3DP");
  fill("Code from the app", "000000");
  await press("Turn on");
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(screen.queryByRole("dialog", { name: "Save your recovery codes" })).toBeNull();
});

it("turns two-step sign-in off with the password", async () => {
  Object.assign(state, { two_step_on: true, recovery_codes_left: 1 });
  show(<TwoStepSection />);
  expect(await screen.findByText("1 recovery code left.")).toBeTruthy();
  await press("Turn off");
  fill("Current password", "correct horse");
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Turn off" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(sent("POST /api/v2/account/second-factors/totp/remove")).toEqual([
    { current_password: "correct horse" },
  ]);
});

it.each([
  ["the profile may not change it", () => void (state.allowed = false)],
  ["an admin is viewing as the account", () => void (auth.isImpersonating = true)],
])("offers no change when %s", async (_case, arrange) => {
  arrange();
  state.passkeys = [PASSKEY];
  stubPasskeys(async () => null);
  show(
    <>
      <TwoStepSection />
      <PasskeysSection />
    </>,
  );
  await screen.findByText("Off");
  await screen.findByText("Laptop");
  expect(screen.queryAllByRole("button")).toEqual([]);
});

it("adds a passkey under the name given", async () => {
  stubPasskeys(async () => ({ toJSON: () => ({ id: "key-1" }) }));
  show(<PasskeysSection />);
  await press("Add a passkey");
  fill("Name", " Laptop ");
  fill("Current password", "correct horse");
  await press("Continue");
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(sent("POST /api/v2/account/passkeys")).toEqual([
    { challenge: "c-1", name: "Laptop", passkey: { id: "key-1" } },
  ]);
});

it("keeps the form when this device already has a passkey", async () => {
  stubPasskeys(() => Promise.reject(new DOMException("exists", "InvalidStateError")));
  show(<PasskeysSection />);
  await press("Add a passkey");
  fill("Name", "Laptop");
  fill("Current password", "correct horse");
  await press("Continue");
  expect((await screen.findByRole("alert")).textContent).toMatch(/already/);
  expect(sent("POST /api/v2/account/passkeys")).toEqual([]);
});

it("removes a passkey with the password", async () => {
  state.passkeys = [PASSKEY];
  stubPasskeys(async () => null);
  show(<PasskeysSection />);
  fireEvent.click(await screen.findByRole("button", { name: /Remove.*Laptop/ }));
  fill("Current password", "correct horse");
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(
    request.mock.calls.find(
      ([op]) => op === "POST /api/v2/account/passkeys/{passkey_id}/remove",
    )![1],
  ).toMatchObject({ path: { passkey_id: "9" }, body: { current_password: "correct horse" } });
});

it("offers no new passkey on an address that can't have them", async () => {
  state.passkeys_available = false;
  stubPasskeys(async () => null);
  show(<PasskeysSection />);
  await screen.findByText("No passkeys yet.");
  expect(screen.queryByRole("button", { name: "Add a passkey" })).toBeNull();
});
