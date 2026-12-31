import { useId, useState, type FormEvent } from "react";
import { Pencil, Plus, Save, Trash2, X } from "lucide-react";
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
  useAddPasskey,
  useRemovePasskey,
  useRenamePasskey,
  useSecondFactors,
  type AccountPasskey,
} from "@/hooks/queries/secondFactors";
import { useOptionalAuth } from "@/hooks/useAuth";
import { useT } from "@/i18n";
import { formatRelativeTime } from "@/lib/date";
import { formatDate } from "@/lib/datetime";
import { refusedPasswordMember } from "@/lib/newPassword";
import { browserSupportsPasskeys, PasskeyError } from "@/lib/passkeys";
import { CurrentPasswordDialog } from "./CurrentPasswordDialog";

const nameMaxLength = 64;

type Open = { kind: "add" } | { kind: "rename" | "remove"; passkey: AccountPasskey };

/** The account's passkeys: add, rename and remove. */
export function PasskeysSection() {
  const t = useT();
  const isImpersonating = useOptionalAuth()?.isImpersonating ?? false;
  const factors = useSecondFactors();
  const remove = useRemovePasskey();
  const [open, setOpen] = useState<Open | null>(null);
  const close = () => setOpen(null);

  const data = factors.data;
  const mayChange = data?.allowed === true && !isImpersonating;

  function body() {
    if (factors.isLoading) {
      return (
        <div role="status" aria-label={t("common.loading")}>
          <Skeleton className="h-9 w-full max-w-md" />
        </div>
      );
    }
    if (!data) {
      return (
        <p className="text-destructive text-sm">{t("web.settings.account.twoStep.loadFailed")}</p>
      );
    }
    return (
      <div className="max-w-2xl space-y-4 text-sm">
        {data.passkeys.length === 0 ? (
          <p className="text-muted-foreground">{t("web.settings.account.passkeys.empty")}</p>
        ) : (
          <ul className="divide-y">
            {data.passkeys.map((passkey) => (
              <PasskeyRow
                key={passkey.id}
                passkey={passkey}
                mayChange={mayChange}
                onRename={() => setOpen({ kind: "rename", passkey })}
                onRemove={() => setOpen({ kind: "remove", passkey })}
              />
            ))}
          </ul>
        )}
        {!data.passkeys_available ? (
          <p className="text-muted-foreground">{t("web.settings.account.passkeys.needsAddress")}</p>
        ) : !mayChange ? (
          !isImpersonating && (
            <p className="text-muted-foreground">{t("web.settings.account.twoStep.unavailable")}</p>
          )
        ) : browserSupportsPasskeys() ? (
          <Button onClick={() => setOpen({ kind: "add" })}>
            <Plus />
            {t("web.settings.account.passkeys.add")}
          </Button>
        ) : (
          <p className="text-muted-foreground">{t("web.settings.account.passkeys.unsupported")}</p>
        )}
      </div>
    );
  }

  return (
    <SettingsGroup
      title={t("web.settings.account.passkeys.title")}
      description={t("web.settings.account.passkeys.description")}
    >
      {body()}
      {open?.kind === "add" && <AddPasskeyDialog onClose={close} />}
      {open?.kind === "rename" && <RenamePasskeyDialog passkey={open.passkey} onClose={close} />}
      {open?.kind === "remove" && (
        <CurrentPasswordDialog
          title={t("web.settings.account.passkeys.removeTitle", {
            name: <span dir="auto">{open.passkey.name}</span>,
          })}
          description={t("web.settings.account.passkeys.removeDescription")}
          submitLabel={t("web.settings.account.passkeys.remove")}
          submitIcon={Trash2}
          destructive
          fallbackError={t("web.settings.account.passkeys.changeFailed")}
          onSubmit={async (currentPassword) => {
            await remove.mutateAsync({ id: open.passkey.id, currentPassword });
            toast.success(t("web.settings.account.passkeys.removed"));
            close();
          }}
          onClose={close}
        />
      )}
    </SettingsGroup>
  );
}

function PasskeyRow({
  passkey,
  mayChange,
  onRename,
  onRemove,
}: {
  passkey: AccountPasskey;
  mayChange: boolean;
  onRename: () => void;
  onRemove: () => void;
}) {
  const t = useT();
  const used = formatRelativeTime(passkey.last_used_at);
  return (
    <li className="flex flex-wrap items-center gap-3 py-3 first:pt-0">
      <div className="min-w-0 flex-1 basis-60 space-y-0.5">
        <p dir="auto" className="font-medium break-words">
          {passkey.name}
        </p>
        <p className="text-muted-foreground flex flex-wrap gap-x-3">
          <span>
            {t("web.settings.account.passkeys.addedAt", {
              date: formatDate(passkey.created_at, "medium"),
            })}
          </span>
          <span>
            {used
              ? t("web.settings.account.passkeys.lastUsed", { when: used })
              : t("web.settings.account.passkeys.neverUsed")}
          </span>
        </p>
        {!passkey.usable && (
          <p className="text-muted-foreground">{t("web.settings.account.passkeys.otherAddress")}</p>
        )}
      </div>
      {mayChange && (
        <div className="flex gap-2">
          <Button
            size="sm"
            variant="outline"
            aria-label={t("web.settings.account.passkeys.renameNamed", { name: passkey.name })}
            onClick={onRename}
          >
            <Pencil />
            {t("web.settings.account.passkeys.rename")}
          </Button>
          <Button
            size="sm"
            variant="outline"
            aria-label={t("web.settings.account.passkeys.removeNamed", { name: passkey.name })}
            onClick={onRemove}
          >
            <Trash2 />
            {t("web.settings.account.passkeys.remove")}
          </Button>
        </div>
      )}
    </li>
  );
}

function AddPasskeyDialog({ onClose }: { onClose: () => void }) {
  const t = useT();
  const nameId = useId();
  const add = useAddPasskey();
  const [name, setName] = useState("");
  return (
    <CurrentPasswordDialog
      title={t("web.settings.account.passkeys.add")}
      description={t("web.settings.account.passkeys.addDescription")}
      submitLabel={t("web.settings.account.passkeys.continue")}
      fallbackError={t("web.settings.account.passkeys.createFailed")}
      describeError={(err) => {
        if (refusedPasswordMember(err, "passkey")) {
          return t("web.settings.account.passkeys.createFailed");
        }
        if (!(err instanceof PasskeyError)) return null;
        switch (err.refusal) {
          case "dismissed":
            return t("web.settings.account.passkeys.notCreated");
          case "duplicate":
            return t("web.settings.account.passkeys.alreadyAdded");
          case "failed":
            return t("web.settings.account.passkeys.createFailed");
        }
      }}
      onSubmit={async (currentPassword) => {
        await add.mutateAsync({ currentPassword, name: name.trim() });
        toast.success(t("web.settings.account.passkeys.added"));
        onClose();
      }}
      onClose={onClose}
    >
      <div className="space-y-2">
        <Label htmlFor={nameId}>{t("web.settings.account.passkeys.name")}</Label>
        <Input
          id={nameId}
          dir="auto"
          value={name}
          onChange={(event) => setName(event.target.value)}
          maxLength={nameMaxLength}
          autoComplete="off"
          // A name of spaces alone is no name.
          pattern=".*\S.*"
          autoFocus
          required
        />
      </div>
    </CurrentPasswordDialog>
  );
}

function RenamePasskeyDialog({
  passkey,
  onClose,
}: {
  passkey: AccountPasskey;
  onClose: () => void;
}) {
  const t = useT();
  const nameId = useId();
  const errorId = useId();
  const rename = useRenamePasskey();
  const [name, setName] = useState(passkey.name);
  const [error, setError] = useState<string | null>(null);

  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    setError(null);
    try {
      await rename.mutateAsync({ id: passkey.id, name: name.trim() });
      onClose();
    } catch (err) {
      setError(v2ErrorText(err, t("web.settings.account.passkeys.changeFailed")));
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !rename.isPending && onClose()}>
      <DialogContent>
        <form onSubmit={(event) => void handleSubmit(event)} className="space-y-4">
          <DialogHeader>
            <DialogTitle>
              {t("web.settings.account.passkeys.renameNamed", {
                name: <span dir="auto">{passkey.name}</span>,
              })}
            </DialogTitle>
            <DialogDescription className="sr-only">
              {t("web.settings.account.passkeys.rename")}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor={nameId}>{t("web.settings.account.passkeys.name")}</Label>
            <Input
              id={nameId}
              dir="auto"
              value={name}
              onChange={(event) => setName(event.target.value)}
              maxLength={nameMaxLength}
              autoComplete="off"
              pattern=".*\S.*"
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
            <Button type="button" variant="outline" disabled={rename.isPending} onClick={onClose}>
              <X />
              {t("common.cancel")}
            </Button>
            <Button type="submit" disabled={rename.isPending}>
              <Save />
              {t("common.save")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
