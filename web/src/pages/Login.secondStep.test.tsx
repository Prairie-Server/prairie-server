// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { v2Problem } from "@/api/v2/problems.test-support";
import loginOk from "../../../contracts/api/v2/fixtures/login_ok.json";
import { renderLogin, signInWithPassword } from "./loginPage.test-support";

const request = vi.hoisted(() => vi.fn());
const completeLogin = vi.hoisted(() => vi.fn());
const login = vi.hoisted(() => vi.fn());
vi.mock("@/api/v2/request", async () => ({
  ...(await vi.importActual<typeof import("@/api/v2/request")>("@/api/v2/request")),
  v2: request,
}));
vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({
    loading: false,
    setupLoading: false,
    setupRequired: false,
    user: null,
    providers: [{ id: "local", mode: "credentials", display_name: "Prairie", default: true }],
    sessionRestoreUnavailable: false,
    sessionRestoreProviderUnavailable: false,
    retrySessionRestore: vi.fn(),
    login,
    completeLogin,
  }),
  getBootstrapProfile: vi.fn(),
}));
vi.mock("@/hooks/usePostSignInNavigation", () => ({
  CHANGE_PASSWORD_PATH: "/change-password",
  usePostSignInNavigation: () => vi.fn(async () => undefined),
}));
vi.mock("@/hooks/useServerBranding", () => ({
  useServerBranding: () => ({ serverName: "Prairie", loginSubtitle: "Sign in" }),
}));
vi.mock("@/hooks/useDocumentTitle", () => ({ useDocumentTitle: vi.fn() }));
vi.mock("@/components/auth/AuthBackground", () => ({ AuthBackground: () => null }));

const STEP = "POST /api/v2/auth/login/second-factor";
let answers: Record<string, () => unknown>;

function secondFactorRequired(methods: string[]) {
  const error = v2Problem(403, "second_factor_required", "Another step is needed.");
  Object.assign(error.problem, {
    second_factor: { challenge: "challenge-1", expires_at: "2030-01-01T00:00:00Z", methods },
  });
  return error;
}

function refused(member: string) {
  const error = v2Problem(422, "validation_failed", "The request is invalid.");
  error.problem.errors = [{ location: `body.${member}`, detail: "is wrong" }] as never;
  return error;
}

function fail(error: unknown): () => never {
  return () => {
    throw error;
  };
}

const sent = (operation: string) =>
  request.mock.calls.filter(([op]) => op === operation).map(([, options]) => options.body);

/** Gives jsdom a browser with passkeys. */
function stubPasskeys(get: () => Promise<unknown>) {
  vi.stubGlobal("PublicKeyCredential", {
    parseCreationOptionsFromJSON: (options: unknown) => options,
    parseRequestOptionsFromJSON: (options: unknown) => options,
  });
  Object.defineProperty(navigator, "credentials", { configurable: true, value: { get } });
}

async function reachSecondStep(methods = ["totp", "recovery_code"]) {
  login.mockRejectedValue(secondFactorRequired(methods));
  renderLogin();
  await screen.findByLabelText("Username");
  await signInWithPassword("alex", "correct horse");
  await screen.findByRole("heading", { name: "One more step" });
}

function answer(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
  fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
}

beforeEach(() => {
  window.sessionStorage.clear();
  completeLogin.mockResolvedValue({});
  answers = {
    "GET /api/v2/capabilities/password-reset": () => ({ revision: "r", state: "available" }),
    "GET /api/v2/auth/passkeys/capability": () => ({ revision: "r", state: "available" }),
    [STEP]: () => loginOk,
  };
  request.mockImplementation(async (operation: string) =>
    operation in answers ? answers[operation]!() : { enabled: false },
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  Reflect.deleteProperty(navigator, "credentials");
  vi.resetAllMocks();
});

it("finishes the sign-in with an authenticator code", async () => {
  await reachSecondStep();
  answer("Code from your authenticator app", "123 456");
  await waitFor(() => expect(completeLogin).toHaveBeenCalled());
  expect(completeLogin.mock.calls[0]![0]).toMatchObject({
    access_token: loginOk.access_token,
    refresh_token: loginOk.refresh_token,
  });
  expect(sent(STEP)).toEqual([{ challenge: "challenge-1", totp_code: "123456" }]);
});

it("keeps the step open after a wrong code", async () => {
  answers[STEP] = fail(refused("totp_code"));
  await reachSecondStep();
  answer("Code from your authenticator app", "000000");
  expect((await screen.findByRole("alert")).textContent).toBe(
    "That code is wrong or has expired. Try again.",
  );
  expect(screen.getByLabelText<HTMLInputElement>("Code from your authenticator app").value).toBe(
    "",
  );
  expect(completeLogin).not.toHaveBeenCalled();
});

it("takes a recovery code instead", async () => {
  await reachSecondStep();
  fireEvent.click(screen.getByRole("button", { name: "Use a recovery code" }));
  answer("Recovery code", "abcd-efgh");
  await waitFor(() => expect(completeLogin).toHaveBeenCalled());
  expect(sent(STEP)).toEqual([{ challenge: "challenge-1", recovery_code: "abcd-efgh" }]);
});

it("asks for the password again once the step has ended", async () => {
  answers[STEP] = fail(v2Problem(401, "challenge_invalid", "The challenge ended."));
  await reachSecondStep();
  answer("Code from your authenticator app", "000000");
  expect(await screen.findByText(/Enter your password again/)).toBeTruthy();
  expect(screen.getByLabelText("Username")).toBeTruthy();
});

it("offers a passkey for the step only where the browser has them", async () => {
  await reachSecondStep(["totp", "recovery_code", "passkey"]);
  expect(screen.queryByRole("button", { name: "Use a passkey" })).toBeNull();
});

it("finishes the step with a passkey", async () => {
  stubPasskeys(async () => ({ toJSON: () => ({ id: "key-1" }) }));
  answers["POST /api/v2/auth/login/second-factor/passkey-options"] = () => ({ options: {} });
  await reachSecondStep(["totp", "recovery_code", "passkey"]);
  fireEvent.click(screen.getByRole("button", { name: "Use a passkey" }));
  await waitFor(() => expect(completeLogin).toHaveBeenCalled());
  expect(sent(STEP)).toEqual([{ challenge: "challenge-1", passkey: { id: "key-1" } }]);
});

it("signs in with a passkey alone", async () => {
  stubPasskeys(async () => ({ toJSON: () => ({ id: "key-1" }) }));
  answers["POST /api/v2/auth/passkeys/options"] = () => ({ challenge: "c-2", options: {} });
  answers["POST /api/v2/auth/passkeys/sign-in"] = () => loginOk;
  renderLogin();
  fireEvent.click(await screen.findByRole("button", { name: "Sign in with a passkey" }));
  await waitFor(() => expect(completeLogin).toHaveBeenCalled());
  expect(sent("POST /api/v2/auth/passkeys/sign-in")).toEqual([
    { challenge: "c-2", passkey: { id: "key-1" } },
  ]);
});

it("says so when the passkey prompt is dismissed", async () => {
  stubPasskeys(() => Promise.reject(new DOMException("dismissed", "NotAllowedError")));
  answers["POST /api/v2/auth/passkeys/options"] = () => ({ challenge: "c-2", options: {} });
  renderLogin();
  fireEvent.click(await screen.findByRole("button", { name: "Sign in with a passkey" }));
  expect(await screen.findByText(/No passkey was used/)).toBeTruthy();
  expect(completeLogin).not.toHaveBeenCalled();
});

it("hides the passkey button when the server does not take them", async () => {
  stubPasskeys(async () => null);
  answers["GET /api/v2/auth/passkeys/capability"] = () => ({ revision: "r", state: "disabled" });
  renderLogin();
  await waitFor(() =>
    expect(request.mock.calls.some(([op]) => op === "GET /api/v2/auth/passkeys/capability")).toBe(
      true,
    ),
  );
  expect(screen.queryByRole("button", { name: "Sign in with a passkey" })).toBeNull();
});
