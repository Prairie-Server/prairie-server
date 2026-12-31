import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Fingerprint, Loader2 } from "lucide-react";
import { v2, v2ErrorText, V2ProblemError, type V2Result } from "@/api/v2/request";
import { Button } from "@/components/ui/button";
import { useT } from "@/i18n";
import { refusedPasswordMember } from "@/lib/newPassword";
import { browserSupportsPasskeys, PasskeyError, readPasskey } from "@/lib/passkeys";

/**
 * Signs in with a passkey alone. Shown only when this browser can use one and
 * the server accepts them.
 */
export function PasskeySignInButton({
  onStart,
  onSignedIn,
  onFailed,
}: {
  onStart: () => void;
  onSignedIn: (pair: V2Result<"POST /api/v2/auth/passkeys/sign-in">) => Promise<void>;
  onFailed: (message: string) => void;
}) {
  const t = useT();
  const [waiting, setWaiting] = useState(false);
  const capability = useQuery({
    queryKey: ["auth", "passkey-capability"],
    queryFn: () => v2("GET /api/v2/auth/passkeys/capability"),
    enabled: browserSupportsPasskeys(),
    retry: false,
  });
  if (capability.data?.state !== "available") return null;

  async function handleSignIn() {
    setWaiting(true);
    onStart();
    try {
      const { challenge, options } = await v2("POST /api/v2/auth/passkeys/options", {
        retryAuthentication: false,
      });
      const passkey = await readPasskey(options);
      const pair = await v2("POST /api/v2/auth/passkeys/sign-in", {
        body: { challenge, passkey },
        retryAuthentication: false,
      });
      await onSignedIn(pair);
    } catch (err) {
      if (err instanceof PasskeyError && err.refusal === "dismissed") {
        onFailed(t("web.auth.login.passkey.unused"));
      } else if (
        refusedPasswordMember(err, "passkey") ||
        (err instanceof V2ProblemError && err.problemType === "challenge_invalid")
      ) {
        onFailed(t("web.auth.login.passkey.failed"));
      } else {
        onFailed(v2ErrorText(err, t("web.auth.login.passkey.failed")));
      }
    } finally {
      setWaiting(false);
    }
  }

  return (
    <Button
      type="button"
      variant="outline"
      className="w-full"
      disabled={waiting}
      onClick={() => void handleSignIn()}
    >
      {waiting ? <Loader2 className="animate-spin" /> : <Fingerprint />}
      {waiting ? t("web.auth.login.passkey.waiting") : t("web.auth.login.passkey.signIn")}
    </Button>
  );
}
