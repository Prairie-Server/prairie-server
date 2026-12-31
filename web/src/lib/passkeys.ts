/**
 * The browser's side of passkeys. The server sends and reads the standard JSON
 * forms (WebAuthn Level 3), so a browser without the JSON helpers is treated
 * as one without passkeys.
 */

export function browserSupportsPasskeys(): boolean {
  return (
    typeof PublicKeyCredential !== "undefined" &&
    typeof PublicKeyCredential.parseCreationOptionsFromJSON === "function" &&
    typeof PublicKeyCredential.parseRequestOptionsFromJSON === "function" &&
    typeof navigator !== "undefined" &&
    !!navigator.credentials
  );
}

/** Why the browser returned no passkey, when it said. */
export type PasskeyRefusal = "dismissed" | "duplicate" | "failed";

export class PasskeyError extends Error {
  readonly refusal: PasskeyRefusal;
  constructor(refusal: PasskeyRefusal, cause?: unknown) {
    super(`The browser returned no passkey: ${refusal}`, { cause });
    this.name = "PasskeyError";
    this.refusal = refusal;
  }
}

function passkeyError(error: unknown): PasskeyError {
  const name = error instanceof Error || error instanceof DOMException ? error.name : "";
  if (name === "NotAllowedError" || name === "AbortError") {
    return new PasskeyError("dismissed", error);
  }
  if (name === "InvalidStateError") return new PasskeyError("duplicate", error);
  return new PasskeyError("failed", error);
}

function toJSON(credential: Credential | null): unknown {
  if (!credential) throw new PasskeyError("dismissed");
  return (credential as PublicKeyCredential).toJSON();
}

/** Asks the browser to make a new passkey for this server. */
export async function createPasskey(options: unknown): Promise<unknown> {
  let credential: Credential | null;
  try {
    credential = await navigator.credentials.create({
      publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(
        options as PublicKeyCredentialCreationOptionsJSON,
      ),
    });
  } catch (error) {
    throw passkeyError(error);
  }
  return toJSON(credential);
}

/** Asks the browser for a passkey this server knows. */
export async function readPasskey(options: unknown): Promise<unknown> {
  let credential: Credential | null;
  try {
    credential = await navigator.credentials.get({
      publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(
        options as PublicKeyCredentialRequestOptionsJSON,
      ),
    });
  } catch (error) {
    throw passkeyError(error);
  }
  return toJSON(credential);
}
