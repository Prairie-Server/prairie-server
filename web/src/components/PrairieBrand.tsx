import { useState } from "react";

import { cn } from "@/lib/utils";
import { useBranding } from "@/hooks/useBranding";
import { PictureImage } from "@/components/PictureImage";

const PRAIRIE_WORDMARK_SRC = "/prairie-wordmark-sidebar.png";
const PRAIRIE_MARK_SRC = "/prairie-icon-128.webp";
// Servers older than the 128 px mark lack it. During a rolling upgrade a new
// bundle can request it from one of them, so fall back to the full-size icon.
const PRAIRIE_MARK_FALLBACK_SRC = "/prairie-icon-1024.png";

export type PrairieBrandVariant = "wordmark" | "mark";

interface PrairieBrandProps {
  className?: string;
  imageClassName?: string;
  variant?: PrairieBrandVariant;
  /** Prairie's own wordmark in another form, for servers without one of their own. */
  prairie?: string;
}

/**
 * Brand mark / wordmark. The bundled mark is a 128 px webp of the 1024² app icon (full-size
 * icon as fallback). The bundled wordmark is that
 * mark plus a "Prairie" lockup on a transparent strip (~274×90). Prefer a
 * custom upload via branding settings for alternate wordmarks. Bundled assets
 * use PictureImage (AVIF → WebP → PNG); custom assets are content-negotiated by
 * the branding API.
 */
export function PrairieBrand({
  className,
  imageClassName,
  variant = "wordmark",
  prairie = PRAIRIE_WORDMARK_SRC,
}: PrairieBrandProps) {
  const isMark = variant === "mark";
  const [markFailed, setMarkFailed] = useState(false);
  const { serverName, wordmarkUrl, markUrl } = useBranding();
  const customSrc = isMark ? markUrl : wordmarkUrl;
  // The bundled mark is the 128 px webp; a server that lacks it falls back to
  // the full-size icon, which ships AVIF/WebP/PNG siblings for PictureImage.
  const useSmallMark = isMark && !customSrc && !markFailed;
  const defaultSrc = isMark ? PRAIRIE_MARK_FALLBACK_SRC : prairie;
  const imageClass = cn("h-full w-full object-contain", isMark && "rounded-lg", imageClassName);
  // Intrinsic pixel size of the bundled assets — helps decode prioritization
  // on high-DPI displays when CSS sizes the element down.
  const intrinsic = isMark ? { width: 1024, height: 1024 } : { width: 274, height: 90 };

  return (
    <span className={cn("block shrink-0", !isMark && "overflow-hidden", className)}>
      {customSrc ? (
        <img src={customSrc} alt={serverName} decoding="async" className={imageClass} />
      ) : useSmallMark ? (
        <img
          src={PRAIRIE_MARK_SRC}
          alt={serverName}
          decoding="async"
          width={128}
          height={128}
          onError={() => setMarkFailed(true)}
          className={imageClass}
        />
      ) : (
        <PictureImage
          src={defaultSrc}
          alt={serverName}
          decoding="async"
          width={intrinsic.width}
          height={intrinsic.height}
          className={imageClass}
        />
      )}
    </span>
  );
}
