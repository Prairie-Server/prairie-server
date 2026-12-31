import { useId, useState, type FormEvent, type ReactNode } from "react";
import { ArrowRight, X, type LucideIcon } from "lucide-react";
import { v2ErrorText } from "@/api/v2/request";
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
import { useT } from "@/i18n";
import { refusedPasswordMember } from "@/lib/newPassword";

/**
 * Asks for the account's current password before a change to how it signs in.
 * It stays open with the reason when the change is refused; the caller closes
 * it on success. `children` are more fields of the same form.
 */
export function CurrentPasswordDialog({
  title,
  description,
  submitLabel,
  submitIcon: SubmitIcon = ArrowRight,
  destructive = false,
  fallbackError,
  describeError,
  children,
  onSubmit,
  onClose,
}: {
  title: ReactNode;
  description: ReactNode;
  submitLabel: string;
  submitIcon?: LucideIcon;
  destructive?: boolean;
  fallbackError: string;
  /** The text for a refusal only the caller knows; null for the usual one. */
  describeError?: (error: unknown) => string | null;
  children?: ReactNode;
  onSubmit: (currentPassword: string) => Promise<unknown>;
  onClose: () => void;
}) {
  const t = useT();
  const passwordId = useId();
  const errorId = useId();
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState(false);

  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    setPending(true);
    setError(null);
    try {
      await onSubmit(password);
    } catch (err) {
      if (refusedPasswordMember(err, "current_password")) {
        setPassword("");
        setError(t("web.settings.account.twoStep.passwordWrong"));
      } else {
        setError(describeError?.(err) ?? v2ErrorText(err, fallbackError));
      }
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !pending && onClose()}>
      <DialogContent>
        <form onSubmit={(event) => void handleSubmit(event)} className="space-y-4">
          <DialogHeader>
            <DialogTitle>{title}</DialogTitle>
            <DialogDescription>{description}</DialogDescription>
          </DialogHeader>
          {children}
          <div className="space-y-2">
            <Label htmlFor={passwordId}>{t("web.settings.account.password.current")}</Label>
            <Input
              id={passwordId}
              type="password"
              autoComplete="current-password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              aria-describedby={error ? errorId : undefined}
              required
            />
          </div>
          {error && (
            <p id={errorId} role="alert" className="text-destructive text-sm">
              {error}
            </p>
          )}
          <DialogFooter>
            <Button type="button" variant="outline" disabled={pending} onClick={onClose}>
              <X />
              {t("common.cancel")}
            </Button>
            <Button
              type="submit"
              variant={destructive ? "destructive" : "default"}
              disabled={pending}
            >
              <SubmitIcon />
              {submitLabel}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
