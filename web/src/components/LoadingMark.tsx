import { PrairieBrand } from "@/components/PrairieBrand";
import { useBranding } from "@/hooks/useBranding";
import { useT } from "@/i18n";
import { cn } from "@/lib/utils";
import "@/styles/loading-mark.css";

type LoadingMarkSize = "screen" | "page" | "panel";

/** The Prairie icon (public/prairie-icon-1024.png), traced so its play button can rise like the sun. */
const PLAY =
  "M430 448 a18 18 0 0 1 28 -15 L606 536 a19 19 0 0 1 0 32 L458 671 a18 18 0 0 1 -28 -15Z";
const HILLS =
  "M0 686 C110 645 210 619 308 619 C380 619 435 636 486 650 C600 636 650 662 758 707 C860 680 910 690 1024 727 V1024 H0Z";

/**
 * The animated loading state: the server's mark, centered in the space the
 * content will fill. `screen` covers the viewport while the app starts, `page`
 * sits where a page is about to be, and `panel` fits a card or a list.
 *
 * It fades in after a beat, so a load that finishes at once shows nothing. The
 * label is for screen readers, and on screen for people who asked for less
 * motion, whose mark holds still.
 */
export function LoadingMark({
  label,
  size = "page",
  className,
}: {
  /** What is loading; "Loading..." when omitted. */
  label?: string;
  size?: LoadingMarkSize;
  className?: string;
}) {
  const t = useT();
  const { markUrl } = useBranding();
  return (
    <div
      role="status"
      aria-live="polite"
      className={cn("loading-mark", className)}
      data-size={size}
    >
      <span aria-hidden="true" className="loading-mark-art">
        {markUrl ? (
          <PrairieBrand variant="mark" className="loading-mark-custom" />
        ) : (
          <svg viewBox="0 0 1024 1024" focusable="false">
            <path className="loading-mark-play" d={PLAY} />
            <path className="loading-mark-hills" d={HILLS} />
          </svg>
        )}
      </span>
      <span className="loading-mark-label">{label ?? t("web.ui.loading")}</span>
    </div>
  );
}
