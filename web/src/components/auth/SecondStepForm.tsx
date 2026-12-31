import { useId, useState, type FormEvent } from "react";
import { ArrowLeft, Fingerprint, KeyRound, Loader2, LogIn, Smartphone } from "lucide-react";
import { v2, v2ErrorText, V2ProblemError, type V2Body, type V2Result } from "@/api/v2/request";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useT } from "@/i18n";
import { refusedPasswordMember } from "@/lib/newPassword";
import { browserSupportsPasskeys, PasskeyError, readPasskey } from "@/lib/passkeys";
import type { SecondStep } from "@/lib/secondStep";

type TokenPair = V2Result<"POST /api/v2/auth/login/second-factor">;
type CodeMethod = "totp" | "recovery_code";

/**
 * The second step of a password sign-in: a code from the authenticator app, a
 * recovery code or a passkey, whichever the account has. Methods this page
 * doesn't know are left out.
 */
export function SecondStepForm({
  step,
  onSignedIn,
  onEnded,
  onBack,
}: {
  step: SecondStep;
  onSignedIn: (pair: TokenPair) => Promise<void>;
  /** The server no longer accepts this step: the password is needed again. */
  onEnded: (message: string) => void;
  onBack: () => void;
}) {
  const t = useT();
  const codeId = useId();
  const messageId = useId();
  const hasTOTP = step.methods.includes("totp");
  const hasRecovery = step.methods.includes("recovery_code");
  const hasPasskey = step.methods.includes("passkey") && browserSupportsPasskeys();
  const [method, setMethod] = useState<CodeMethod>(hasTOTP ? "totp" : "recovery_code");
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState<"code" | "passkey" | null>(null);
  const [error, setError] = useState<string | null>(null);

  function failureText(err: unknown): string {
    if (err instanceof PasskeyError) {
      return err.refusal === "dismissed"
        ? t("web.auth.login.passkey.unused")
        : t("web.auth.login.passkey.failed");
    }
    if (refusedPasswordMember(err, "totp_code")) return t("web.auth.secondStep.codeWrong");
    if (refusedPasswordMember(err, "recovery_code")) return t("web.auth.secondStep.recoveryWrong");
    if (refusedPasswordMember(err, "passkey")) return t("web.auth.login.passkey.failed");
    return v2ErrorText(err, t("web.auth.secondStep.failed"));
  }

  async function complete(
    kind: "code" | "passkey",
    answer: () => Promise<V2Body<"POST /api/v2/auth/login/second-factor">>,
  ) {
    setBusy(kind);
    setError(null);
    try {
      const body = await answer();
      const pair = await v2("POST /api/v2/auth/login/second-factor", {
        body,
        retryAuthentication: false,
      });
      await onSignedIn(pair);
    } catch (err) {
      if (err instanceof V2ProblemError && err.problemType === "challenge_invalid") {
        onEnded(t("web.auth.secondStep.ended"));
        return;
      }
      setError(failureText(err));
      if (kind === "code") setCode("");
    } finally {
      setBusy(null);
    }
  }

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    const answer = code.trim();
    void complete("code", async () =>
      method === "totp"
        ? { challenge: step.challenge, totp_code: answer.replace(/\s/g, "") }
        : { challenge: step.challenge, recovery_code: answer },
    );
  }

  function handlePasskey() {
    void complete("passkey", async () => {
      const { options } = await v2("POST /api/v2/auth/login/second-factor/passkey-options", {
        body: { challenge: step.challenge },
        retryAuthentication: false,
      });
      return { challenge: step.challenge, passkey: await readPasskey(options) };
    });
  }

  function switchTo(next: CodeMethod) {
    setMethod(next);
    setCode("");
    setError(null);
  }

  const recovery = method === "recovery_code";
  const describedBy = [error && messageId, recovery && `${codeId}-hint`].filter(Boolean).join(" ");

  return (
    <div className="space-y-4">
      <div>
        <h2 className="text-lg font-semibold">{t("web.auth.secondStep.title")}</h2>
        <p className="text-muted-foreground mt-1 text-sm">{t("web.auth.secondStep.description")}</p>
      </div>
      {error && (
        <div
          id={messageId}
          role="alert"
          className="border-destructive/30 bg-destructive/10 text-destructive-label rounded-md border p-3 text-sm"
        >
          {error}
        </div>
      )}
      {(hasTOTP || hasRecovery) && (
        <form onSubmit={handleSubmit} className="space-y-4">
          <div className="space-y-2">
            <Label htmlFor={codeId}>
              {recovery
                ? t("web.auth.secondStep.recoveryCode")
                : t("web.auth.secondStep.authenticatorCode")}
            </Label>
            <Input
              // Remounted per method, so the new field takes the focus.
              key={method}
              id={codeId}
              dir="ltr"
              value={code}
              onChange={(event) => setCode(event.target.value)}
              inputMode={recovery ? "text" : "numeric"}
              autoComplete={recovery ? "off" : "one-time-code"}
              autoCapitalize="none"
              spellCheck={false}
              aria-describedby={describedBy || undefined}
              autoFocus
              required
            />
            {recovery && (
              <p id={`${codeId}-hint`} className="text-muted-foreground text-xs">
                {t("web.auth.secondStep.recoveryHint")}
              </p>
            )}
          </div>
          <Button type="submit" className="w-full" disabled={busy !== null}>
            {busy === "code" ? <Loader2 className="animate-spin" /> : <LogIn />}
            {busy === "code" ? t("web.auth.login.signingIn") : t("web.auth.signIn")}
          </Button>
        </form>
      )}
      <div className="space-y-2">
        {hasPasskey && (
          <Button
            type="button"
            variant="outline"
            className="w-full"
            disabled={busy !== null}
            onClick={handlePasskey}
          >
            {busy === "passkey" ? <Loader2 className="animate-spin" /> : <Fingerprint />}
            {busy === "passkey"
              ? t("web.auth.login.passkey.waiting")
              : t("web.auth.secondStep.usePasskey")}
          </Button>
        )}
        {hasTOTP && hasRecovery && (
          <Button
            type="button"
            variant="ghost"
            className="w-full"
            disabled={busy !== null}
            onClick={() => switchTo(recovery ? "totp" : "recovery_code")}
          >
            {recovery ? <Smartphone /> : <KeyRound />}
            {recovery
              ? t("web.auth.secondStep.useAuthenticator")
              : t("web.auth.secondStep.useRecovery")}
          </Button>
        )}
        <Button
          type="button"
          variant="ghost"
          className="w-full"
          disabled={busy !== null}
          onClick={onBack}
        >
          <ArrowLeft />
          {t("common.back")}
        </Button>
      </div>
    </div>
  );
}
