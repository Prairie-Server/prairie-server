import { useRef, useState } from "react";
import { RotateCcw } from "lucide-react";
import { toast } from "sonner";
import type { AdminUser } from "@/api/types";
import { v2ErrorText } from "@/api/v2/request";
import { ConfirmDialog } from "@/components/ConfirmDialog";
import { SettingsGroup } from "@/components/settings/SettingsGroup";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import {
  useAdminUserSecondFactors,
  useResetAdminUserSecondFactors,
} from "@/hooks/queries/admin/secondFactors";
import { useT } from "@/i18n";

/**
 * Whether an account has two-step sign-in and passkeys, with a reset for a
 * person who lost them. `manageable` mirrors the Owner rules the server
 * applies; without it there is no button.
 */
export function AdminSecondFactorsPanel({
  user,
  manageable,
}: {
  user: Pick<AdminUser, "id" | "username">;
  manageable: boolean;
}) {
  const t = useT();
  const factors = useAdminUserSecondFactors(user.id);
  const reset = useResetAdminUserSecondFactors();
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // The dialog asks to close on the confirming click. That one request is
  // ignored, so a refusal has somewhere to show.
  const keepOpen = useRef(false);
  const data = factors.data;
  const present = data !== undefined && (data.two_step_on || data.passkey_count > 0);
  const username = <span dir="auto">{user.username}</span>;

  async function handleReset() {
    setError(null);
    try {
      await reset.mutateAsync(user.id);
      setConfirming(false);
      toast.success(t("web.admin.users.secondFactors.resetDone", { username }));
    } catch (err) {
      setError(v2ErrorText(err, t("web.admin.users.secondFactors.resetFailed")));
    }
  }

  return (
    <SettingsGroup
      title={t("web.admin.users.secondFactors.title")}
      description={t("web.admin.users.secondFactors.description")}
    >
      {factors.isLoading ? (
        <div role="status" aria-label={t("common.loading")}>
          <Skeleton className="h-9 w-full max-w-md" />
        </div>
      ) : !data ? (
        <p className="text-destructive text-sm">{t("web.admin.users.secondFactors.loadFailed")}</p>
      ) : (
        <div className="flex flex-wrap items-center gap-3 text-sm">
          <div className="min-w-0 flex-1 basis-60 space-y-0.5">
            {!present && (
              <p className="text-muted-foreground">{t("web.admin.users.secondFactors.none")}</p>
            )}
            {data.two_step_on && <p>{t("web.admin.users.secondFactors.twoStepOn")}</p>}
            {data.passkey_count > 0 && (
              <p>
                {t("web.admin.users.secondFactors.passkeys", {
                  count: data.passkey_count,
                  count_text: String(data.passkey_count),
                })}
              </p>
            )}
          </div>
          {present && manageable && (
            <Button
              size="sm"
              variant="outline"
              onClick={() => {
                setError(null);
                setConfirming(true);
              }}
            >
              <RotateCcw />
              {t("web.admin.users.secondFactors.reset")}
            </Button>
          )}
        </div>
      )}
      <ConfirmDialog
        open={confirming}
        onOpenChange={(open) => {
          if (!open && (keepOpen.current || reset.isPending)) {
            keepOpen.current = false;
            return;
          }
          setConfirming(open);
        }}
        title={t("web.admin.users.secondFactors.resetTitle", { username: user.username })}
        description={t("web.admin.users.secondFactors.resetDescription")}
        confirmLabel={t("web.admin.users.secondFactors.reset")}
        variant="destructive"
        icon={RotateCcw}
        onConfirm={() => {
          keepOpen.current = true;
          void handleReset();
        }}
        isPending={reset.isPending}
        error={error}
      />
    </SettingsGroup>
  );
}
