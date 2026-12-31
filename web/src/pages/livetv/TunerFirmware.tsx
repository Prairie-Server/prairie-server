import { useState } from "react";
import { Download, X, ArrowRight } from "lucide-react";
import type { LiveTVTuner } from "@/api/types";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { useInstallLiveTVTunerFirmware } from "@/hooks/queries/useLiveTV";
import { useT } from "@/i18n";

/** Installs the firmware a tuner offers. Renders nothing when it is up to date. */
export function TunerFirmwareButton({ tuner }: { tuner: LiveTVTuner }) {
  const t = useT();
  const [confirming, setConfirming] = useState(false);
  const installFirmware = useInstallLiveTVTunerFirmware();
  const updating = tuner.status === "updating";

  if (!tuner.firmware_update && !updating) return null;

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        disabled={updating || installFirmware.isPending}
        onClick={() => setConfirming(true)}
      >
        <Download />
        {updating ? t("web.livetv.firmware.updating") : t("web.livetv.firmware.update")}
      </Button>
      <AlertDialog open={confirming} onOpenChange={setConfirming}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("web.livetv.firmware.confirm.title")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("web.livetv.firmware.confirm.body", {
                tuner: tuner.model || tuner.device_id,
                version: tuner.firmware_update,
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>
              <X />
              {t("common.cancel")}
            </AlertDialogCancel>
            <AlertDialogAction onClick={() => installFirmware.mutate(tuner.id)}>
              <ArrowRight />

              {t("web.livetv.firmware.update")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
