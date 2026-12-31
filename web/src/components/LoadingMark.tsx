import { PrairieBrand } from "@/components/PrairieBrand";
import { useBranding } from "@/hooks/useBranding";
import { useT } from "@/i18n";
import { cn } from "@/lib/utils";
import "@/styles/loading-mark.css";

type LoadingMarkSize = "screen" | "page" | "panel";

/** The flat Prairie mark (public/prairie-mark-flat.svg), bottom piece first so it lights upward. */
const MARK_PIECES = [
  {
    fill: "#FA7604",
    d: "M0.167,739.150 A27.000,27.000 0 0 1 13.667,715.767 L225.667,593.369 A27.000,27.000 0 0 1 266.167,616.752 L266.167,705.898 A27.000,27.000 0 0 1 252.667,729.281 L40.667,851.679 A27.000,27.000 0 0 1 0.167,828.296 Z M81.167,731.897 A11.000,11.000 0 0 1 86.667,722.371 L168.667,675.028 A11.000,11.000 0 0 1 185.167,684.554 L185.167,713.151 A11.000,11.000 0 0 1 179.667,722.677 L97.667,770.020 A11.000,11.000 0 0 1 81.167,760.494 Z",
  },
  {
    fill: "#F50B4F",
    d: "M0.167,547.750 A27.000,27.000 0 0 1 13.667,524.367 L225.667,401.969 A27.000,27.000 0 0 1 266.167,425.352 L266.167,514.498 A27.000,27.000 0 0 1 252.667,537.881 L40.667,660.279 A27.000,27.000 0 0 1 0.167,636.896 Z M81.167,540.497 A11.000,11.000 0 0 1 86.667,530.971 L168.667,483.628 A11.000,11.000 0 0 1 185.167,493.154 L185.167,521.751 A11.000,11.000 0 0 1 179.667,531.277 L97.667,578.620 A11.000,11.000 0 0 1 81.167,569.094 Z",
  },
  {
    fill: "#0034FB",
    d: "M0.167,356.350 A27.000,27.000 0 0 1 13.667,332.967 L225.667,210.569 A27.000,27.000 0 0 1 266.167,233.952 L266.167,323.098 A27.000,27.000 0 0 1 252.667,346.481 L40.667,468.879 A27.000,27.000 0 0 1 0.167,445.496 Z M81.167,349.097 A11.000,11.000 0 0 1 86.667,339.571 L168.667,292.228 A11.000,11.000 0 0 1 185.167,301.754 L185.167,330.351 A11.000,11.000 0 0 1 179.667,339.877 L97.667,387.220 A11.000,11.000 0 0 1 81.167,377.694 Z",
  },
  {
    fill: "#0034FB",
    d: "M0.167,24.131 A24.000,24.000 0 0 1 36.167,3.346 L239.822,120.927 A24.000,24.000 0 0 1 239.822,162.496 L36.167,280.077 A24.000,24.000 0 0 1 0.167,259.292 Z",
  },
];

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
          <svg viewBox="0 0 266.2084 855.3524" focusable="false">
            {MARK_PIECES.map((piece) => (
              <path key={piece.d} d={piece.d} fill={piece.fill} fillRule="evenodd" />
            ))}
          </svg>
        )}
      </span>
      <span className="loading-mark-label">{label ?? t("web.ui.loading")}</span>
    </div>
  );
}
