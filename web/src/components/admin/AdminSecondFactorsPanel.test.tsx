// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import { v2Problem } from "@/api/v2/problems.test-support";
import { AdminSecondFactorsPanel } from "./AdminSecondFactorsPanel";

const get = vi.hoisted(() => vi.fn());
const reset = vi.hoisted(() => vi.fn());
vi.mock("@/api/v2/adminUsers", () => ({
  getAdminUserSecondFactors: get,
  resetAdminUserSecondFactors: reset,
}));
vi.mock("sonner", () => ({ toast: { success: vi.fn() } }));

function show(manageable = true) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <AdminSecondFactorsPanel user={{ id: 7, username: "alex" }} manageable={manageable} />
    </QueryClientProvider>,
  );
}

afterEach(() => {
  cleanup();
  vi.resetAllMocks();
});

it("resets an account's factors after a confirmation", async () => {
  get.mockResolvedValueOnce({ two_step_on: true, passkey_count: 2 });
  get.mockResolvedValue({ two_step_on: false, passkey_count: 0 });
  reset.mockResolvedValue(undefined);
  show();
  fireEvent.click(await screen.findByRole("button", { name: "Reset" }));
  expect(reset).not.toHaveBeenCalled();
  fireEvent.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Reset" }),
  );
  expect(await screen.findByText("Not set up")).toBeTruthy();
  expect(reset).toHaveBeenCalledWith(7);
});

it("keeps the confirmation open with the server's refusal", async () => {
  get.mockResolvedValue({ two_step_on: true, passkey_count: 0 });
  const refusal = v2Problem(403, "permission_denied", "Only the Owner can do this.");
  reset.mockRejectedValue(refusal);
  show();
  fireEvent.click(await screen.findByRole("button", { name: "Reset" }));
  const dialog = await screen.findByRole("alertdialog");
  fireEvent.click(within(dialog).getByRole("button", { name: "Reset" }));
  expect(await within(dialog).findByText(refusal.message)).toBeTruthy();
});

it.each([
  ["nothing is set up", { two_step_on: false, passkey_count: 0 }, true],
  ["the admin may not manage the account", { two_step_on: true, passkey_count: 0 }, false],
])("has no reset when %s", async (_case, answer, manageable) => {
  get.mockResolvedValue(answer);
  show(manageable);
  await waitFor(() => expect(screen.queryByRole("status")).toBeNull());
  expect(screen.queryByRole("button", { name: "Reset" })).toBeNull();
});
