import { Loader2, QrCode, RotateCcw } from "lucide-react";
import QRCode from "react-qr-code";
import type { V2Result } from "@/api/v2/request";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import { useT } from "@/i18n";
import { formatDeviceCode, spokenDeviceCode } from "@/lib/deviceCode";

/** Signs this browser in by approving a code on a device that is signed in. */
export function QuickConnectPanel({
  session,
  starting,
  statusText,
  onStart,
  onStartOver,
}: {
  session: V2Result<"POST /api/v2/auth/device/start"> | null;
  starting: boolean;
  statusText: string | null;
  onStart: () => void;
  onStartOver: () => void;
}) {
  const t = useT();
  return (
    <div className="space-y-4">
      <Separator />
      <div className="space-y-3">
        <div>
          <h2 className="text-sm font-semibold">Quick Connect</h2>
          <p className="text-muted-foreground mt-1 text-sm">
            Show a code, then approve from Settings → Quick Connect on a signed-in device.
          </p>
        </div>
        {!session ? (
          <Button
            type="button"
            variant="outline"
            className="w-full"
            disabled={starting}
            onClick={onStart}
          >
            {starting ? <Loader2 className="animate-spin" /> : <QrCode />}
            {starting ? "Generating code..." : "Show Quick Connect code"}
          </Button>
        ) : (
          <div className="border-border/60 bg-background/50 space-y-4 rounded-md border p-4">
            <div className="flex justify-center rounded-md bg-white p-3">
              <QRCode value={session.verification_uri_complete} size={176} />
            </div>
            <div className="space-y-1 text-center">
              <p className="text-muted-foreground text-sm">
                {t("web.auth.login.device.goToAndEnter", {
                  url: session.verification_uri,
                  address: (chunks) => (
                    <code className="text-foreground [font-family:inherit] break-all">
                      {chunks}
                    </code>
                  ),
                })}
              </p>
              <div
                className="font-mono text-2xl font-semibold tracking-[0.12em]"
                aria-hidden="true"
              >
                {formatDeviceCode(session.user_code)}
              </div>
              <span className="sr-only">{spokenDeviceCode(session.user_code)}</span>
            </div>
            <div className="space-y-2">
              <Button type="button" variant="outline" className="w-full" onClick={onStartOver}>
                <RotateCcw />
                {t("web.auth.login.device.startOver")}
              </Button>
              <p className="text-muted-foreground text-center text-sm">{statusText}</p>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
