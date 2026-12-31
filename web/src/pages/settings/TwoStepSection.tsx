import { useId, useState, type FormEvent } from "react";
import { Check, Copy, RefreshCw, ShieldCheck, ShieldOff, X } from "lucide-react";
import QRCode from "react-qr-code";
import { toast } from "sonner";
import { v2ErrorText } from "@/api/v2/request";
import { SettingsGroup } from "@/components/settings/SettingsGroup";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import {
  useBeginTwoStep,
  useConfirmTwoStep,
  useReplaceRecoveryCodes,
  useSecondFactors,
  useTurnOffTwoStep,
} from "@/hooks/queries/secondFactors";
import { useOptionalAuth } from "@/hooks/useAuth";
import { useT } from "@/i18n";
import { copyTextToClipboard } from "@/lib/clipboard";
import { formatDate } from "@/lib/datetime";
import { refusedPasswordMember } from "@/lib/newPassword";
import { CurrentPasswordDialog } from "./CurrentPasswordDialog";

type Setup = { secret: string; uri: string };
type Open =
  | { kind: "setUp" | "turnOff" | "newCodes" }
  | { kind: "scan"; setup: Setup }
  | { kind: "codes"; codes: string[] };

/** Two-step sign-in for the account: an authenticator app and its recovery codes. */
export function TwoStepSection() {
  const t = useT();
  const isImpersonating = useOptionalAuth()?.isImpersonating ?? false;
  const factors = useSecondFactors();
  const begin = useBeginTwoStep();
  const turnOff = useTurnOffTwoStep();
  const replaceCodes = useReplaceRecoveryCodes();
  const [open, setOpen] = useState<Open | null>(null);
  const close = () => setOpen(null);

  const data = factors.data;
  const failed = t("web.settings.account.twoStep.failed");
  const mayChange = data?.allowed === true && !isImpersonating;
  const codesLeft = data?.recovery_codes_left ?? 0;

  function body() {
    if (factors.isLoading) {
      return (
        <div role="status" aria-label={t("web.settings.account.twoStep.loading")}>
          <Skeleton className="h-9 w-full max-w-md" />
        </div>
      );
    }
    if (!data) {
      return (
        <p className="text-destructive text-sm">{t("web.settings.account.twoStep.loadFailed")}</p>
      );
    }
    if (!data.two_step_on && !data.totp_available) {
      return (
        <p className="text-muted-foreground text-sm">
          {t("web.settings.account.twoStep.unavailableServer")}
        </p>
      );
    }
    return (
      <div className="max-w-2xl space-y-4 text-sm">
        <div className="space-y-1">
          <p className="font-medium">
            {!data.two_step_on
              ? t("web.settings.account.twoStep.off")
              : data.two_step_since
                ? t("web.settings.account.twoStep.since", {
                    date: formatDate(data.two_step_since, "medium"),
                  })
                : t("web.settings.account.twoStep.on")}
          </p>
          {data.two_step_on && (
            <p className={codesLeft === 0 ? "text-destructive" : "text-muted-foreground"}>
              {t("web.settings.account.twoStep.codesLeft", {
                count: codesLeft,
                count_text: String(codesLeft),
              })}
            </p>
          )}
        </div>
        <p className="text-muted-foreground">
          {mayChange || isImpersonating
            ? t("web.settings.account.twoStep.passwordOnlyApps")
            : t("web.settings.account.twoStep.unavailable")}
        </p>
        {mayChange && (
          <div className="flex flex-wrap gap-2">
            {data.two_step_on ? (
              <>
                <Button variant="outline" onClick={() => setOpen({ kind: "newCodes" })}>
                  <RefreshCw />
                  {t("web.settings.account.twoStep.codesNew")}
                </Button>
                <Button variant="outline" onClick={() => setOpen({ kind: "turnOff" })}>
                  <ShieldOff />
                  {t("web.settings.account.twoStep.turnOff")}
                </Button>
              </>
            ) : (
              <Button onClick={() => setOpen({ kind: "setUp" })}>
                <ShieldCheck />
                {t("web.settings.account.twoStep.setUp")}
              </Button>
            )}
          </div>
        )}
      </div>
    );
  }

  return (
    <SettingsGroup
      title={t("web.settings.account.twoStep.title")}
      description={t("web.settings.account.twoStep.description")}
    >
      {body()}
      {open?.kind === "setUp" && (
        <CurrentPasswordDialog
          title={t("web.settings.account.twoStep.setUpTitle")}
          description={t("web.settings.account.twoStep.passwordOnlyApps")}
          submitLabel={t("web.settings.account.passkeys.continue")}
          fallbackError={failed}
          onSubmit={async (password) =>
            setOpen({ kind: "scan", setup: await begin.mutateAsync(password) })
          }
          onClose={close}
        />
      )}
      {open?.kind === "scan" && (
        <ScanDialog
          setup={open.setup}
          onConfirmed={(codes) => {
            toast.success(t("web.settings.account.twoStep.turnedOn"));
            setOpen({ kind: "codes", codes });
          }}
          onClose={close}
        />
      )}
      {open?.kind === "codes" && <RecoveryCodesDialog codes={open.codes} onSaved={close} />}
      {open?.kind === "newCodes" && (
        <CurrentPasswordDialog
          title={t("web.settings.account.twoStep.codesNew")}
          description={t("web.settings.account.twoStep.codesNewDescription")}
          submitLabel={t("web.settings.account.passkeys.continue")}
          fallbackError={failed}
          onSubmit={async (password) =>
            setOpen({ kind: "codes", codes: (await replaceCodes.mutateAsync(password)).codes })
          }
          onClose={close}
        />
      )}
      {open?.kind === "turnOff" && (
        <CurrentPasswordDialog
          title={t("web.settings.account.twoStep.turnOffTitle")}
          description={t("web.settings.account.twoStep.turnOffDescription")}
          submitLabel={t("web.settings.account.twoStep.turnOff")}
          submitIcon={ShieldOff}
          destructive
          fallbackError={failed}
          onSubmit={async (password) => {
            await turnOff.mutateAsync(password);
            toast.success(t("web.settings.account.twoStep.turnedOff"));
            close();
          }}
          onClose={close}
        />
      )}
    </SettingsGroup>
  );
}

function ScanDialog({
  setup,
  onConfirmed,
  onClose,
}: {
  setup: Setup;
  onConfirmed: (codes: string[]) => void;
  onClose: () => void;
}) {
  const t = useT();
  const codeId = useId();
  const errorId = useId();
  const confirm = useConfirmTwoStep();
  const [code, setCode] = useState("");
  const [error, setError] = useState<string | null>(null);

  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    setError(null);
    try {
      onConfirmed((await confirm.mutateAsync(code.replace(/\s/g, ""))).codes);
    } catch (err) {
      setCode("");
      setError(
        refusedPasswordMember(err, "code")
          ? t("web.settings.account.twoStep.codeWrong")
          : v2ErrorText(err, t("web.settings.account.twoStep.failed")),
      );
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !confirm.isPending && onClose()}>
      <DialogContent>
        <form onSubmit={(event) => void handleSubmit(event)} className="space-y-4">
          <DialogHeader>
            <DialogTitle>{t("web.settings.account.twoStep.setUpTitle")}</DialogTitle>
            <DialogDescription>{t("web.settings.account.twoStep.scan")}</DialogDescription>
          </DialogHeader>
          {/* White in both themes: a phone reads a dark code on a light ground. */}
          <div className="flex justify-center rounded-md bg-white p-3">
            <QRCode value={setup.uri} size={176} />
          </div>
          <p className="text-muted-foreground text-sm">
            {t("web.settings.account.twoStep.secret", {
              secret: setup.secret,
              key: (chunks) => (
                <code dir="ltr" className="text-foreground break-all select-all">
                  {chunks}
                </code>
              ),
            })}
          </p>
          <div className="space-y-2">
            <Label htmlFor={codeId}>{t("web.settings.account.twoStep.codeLabel")}</Label>
            <Input
              id={codeId}
              dir="ltr"
              value={code}
              onChange={(event) => setCode(event.target.value)}
              inputMode="numeric"
              autoComplete="one-time-code"
              aria-describedby={error ? errorId : undefined}
              autoFocus
              required
            />
          </div>
          {error && (
            <p id={errorId} role="alert" className="text-destructive text-sm">
              {error}
            </p>
          )}
          <DialogFooter>
            <Button type="button" variant="outline" disabled={confirm.isPending} onClick={onClose}>
              <X />
              {t("common.cancel")}
            </Button>
            <Button type="submit" disabled={confirm.isPending}>
              <Check />
              {t("web.settings.account.twoStep.confirm")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** The only time the recovery codes are shown, so only its button closes it. */
function RecoveryCodesDialog({ codes, onSaved }: { codes: string[]; onSaved: () => void }) {
  const t = useT();
  async function copy() {
    try {
      await copyTextToClipboard(codes.join("\n"));
      toast.success(t("web.settings.account.twoStep.codesCopied"));
    } catch {
      toast.error(t("web.settings.account.twoStep.failed"));
    }
  }
  return (
    <Dialog open>
      <DialogContent showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{t("web.settings.account.twoStep.codesTitle")}</DialogTitle>
          <DialogDescription>
            {t("web.settings.account.twoStep.codesDescription")}
          </DialogDescription>
        </DialogHeader>
        <ul dir="ltr" className="grid gap-2 rounded-md border p-3 text-sm sm:grid-cols-2">
          {codes.map((code) => (
            <li key={code}>
              <code className="select-all">{code}</code>
            </li>
          ))}
        </ul>
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => void copy()}>
            <Copy />
            {t("web.settings.account.twoStep.codesCopy")}
          </Button>
          <Button type="button" onClick={onSaved}>
            <Check />
            {t("web.settings.account.twoStep.codesSaved")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
