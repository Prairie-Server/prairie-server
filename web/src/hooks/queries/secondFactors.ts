import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import {
  captureProfileRequestContext,
  captureSessionIdentity,
  isSessionIdentityCurrent,
  StaleApiRequestContextError,
  type ProfileRequestContextSnapshot,
} from "@/api/client";
import { v2, type V2Result } from "@/api/v2/request";
import { createPasskey } from "@/lib/passkeys";

/** The account's two-step sign-in and passkeys. */
export type SecondFactors = V2Result<"GET /api/v2/account/second-factors">;
export type AccountPasskey = SecondFactors["passkeys"][number];

export const secondFactorKeys = {
  account: () => ["account", "second-factors"] as const,
};

export function useSecondFactors() {
  return useQuery({
    queryKey: secondFactorKeys.account(),
    queryFn: () => v2("GET /api/v2/account/second-factors"),
  });
}

/**
 * A change to the account's second factors. The answer may hold a secret, so
 * it is dropped with the component, and it is refused when another account has
 * signed in since.
 */
function useSecondFactorChange<Input, Result>(
  change: (input: Input, options: ChangeOptions) => Promise<Result>,
) {
  const queryClient = useQueryClient();
  return useMutation({
    retry: false,
    gcTime: 0,
    mutationFn: async (input: Input) => {
      const session = captureSessionIdentity();
      const result = await change(input, {
        profileContext: captureProfileRequestContext() ?? undefined,
        retryAuthentication: false,
      });
      if (!isSessionIdentityCurrent(session)) throw new StaleApiRequestContextError();
      return result;
    },
    // Also after a refusal: "already on" means this page is out of date.
    onSettled: () => void queryClient.invalidateQueries({ queryKey: secondFactorKeys.account() }),
  });
}

type ChangeOptions = {
  profileContext: ProfileRequestContextSnapshot | undefined;
  retryAuthentication: false;
};

/** Starts setup: the answer is the secret for the authenticator app. */
export function useBeginTwoStep() {
  return useSecondFactorChange((currentPassword: string, options) =>
    v2("POST /api/v2/account/second-factors/totp", {
      body: { current_password: currentPassword },
      ...options,
    }),
  );
}

/** Turns two-step sign-in on with a first code: the answer is the recovery codes. */
export function useConfirmTwoStep() {
  return useSecondFactorChange((code: string, options) =>
    v2("POST /api/v2/account/second-factors/totp/confirm", { body: { code }, ...options }),
  );
}

export function useTurnOffTwoStep() {
  return useSecondFactorChange((currentPassword: string, options) =>
    v2("POST /api/v2/account/second-factors/totp/remove", {
      body: { current_password: currentPassword },
      ...options,
    }),
  );
}

export function useReplaceRecoveryCodes() {
  return useSecondFactorChange((currentPassword: string, options) =>
    v2("POST /api/v2/account/second-factors/recovery-codes", {
      body: { current_password: currentPassword },
      ...options,
    }),
  );
}

/** Asks the browser for a new passkey and stores it on the account. */
export function useAddPasskey() {
  return useSecondFactorChange(
    async (input: { currentPassword: string; name: string }, options) => {
      const start = await v2("POST /api/v2/account/passkeys/options", {
        body: { current_password: input.currentPassword },
        ...options,
      });
      const passkey = await createPasskey(start.options);
      return v2("POST /api/v2/account/passkeys", {
        body: { challenge: start.challenge, name: input.name, passkey },
        ...options,
      });
    },
  );
}

export function useRenamePasskey() {
  return useSecondFactorChange((input: { id: string; name: string }, options) =>
    v2("PUT /api/v2/account/passkeys/{passkey_id}/name", {
      path: { passkey_id: input.id },
      body: { name: input.name },
      ...options,
    }),
  );
}

export function useRemovePasskey() {
  return useSecondFactorChange((input: { id: string; currentPassword: string }, options) =>
    v2("POST /api/v2/account/passkeys/{passkey_id}/remove", {
      path: { passkey_id: input.id },
      body: { current_password: input.currentPassword },
      ...options,
    }),
  );
}
