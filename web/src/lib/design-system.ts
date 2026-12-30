// Class strings shared across pages. Design guidance lives in web/docs/design-system.md.

/**
 * Hero banner container sizing — shared between HeroBanner and Home skeletons.
 * Full-bleed first viewport; no inset rounded media cards.
 * It is a minimum height, not a fixed one: a title that wraps to several
 * lines on a short viewport makes the hero taller instead of pushing the
 * title out of its top edge. Everything inside the hero other
 * than its bottom-anchored text block is absolutely positioned.
 */
export const HERO_BANNER_SIZE =
  "min-h-[clamp(380px,54dvh,760px)] lg:min-h-[clamp(380px,66dvh,760px)]";

/**
 * Taller cinematic hero sizing used by the Library page Recommended tab.
 * The marquee header sits on top, so the hero needs extra height to
 * keep the title block comfortably clear of the nav bar.
 */
export const HERO_BANNER_SIZE_TALL =
  "min-h-[clamp(420px,60dvh,760px)] lg:min-h-[clamp(420px,72dvh,760px)]";

/**
 * Compact brand welcome used only on an empty Home (no sections yet).
 * Content-sized — not a viewport plane — so it never delays carousel discovery.
 * Populated homes with no featured slot skip this and open on section rows.
 */
export const HOME_BRAND_HERO_SIZE = "py-6 sm:py-8";
