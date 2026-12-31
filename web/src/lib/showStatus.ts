import { t, type MessageKey, type Translate } from "@/i18n";
import { humanizeCode } from "@/lib/humanize";

type ShowStatusKey = "Returning" | "Ended" | "Cancelled" | "Upcoming";

/**
 * The status as the English badge key a viewer's per-value image matches (see
 * `getValueKey`), or the API's own value when it is not one we know.
 */
export function showStatusKey(value: string | undefined): string | null {
  if (!value) return null;
  switch (value.toLowerCase()) {
    case "returning":
    case "returning series":
    case "continuing":
    case "in_production":
    case "in production":
      return "Returning";
    case "ended":
      return "Ended";
    case "cancelled":
    case "canceled":
      return "Cancelled";
    case "upcoming":
    case "planned":
      return "Upcoming";
    default:
      return value;
  }
}

const SHOW_STATUS_LABELS: Record<ShowStatusKey, () => string> = {
  Returning: () => t("web.settings.overlays.badge.showStatus.value.returning"),
  Ended: () => t("web.settings.overlays.badge.showStatus.value.ended"),
  Cancelled: () => t("web.settings.overlays.badge.showStatus.value.cancelled"),
  Upcoming: () => t("web.settings.overlays.badge.showStatus.value.upcoming"),
};

/** The badge text: the known statuses in the interface language, any other value as words. */
export function showStatusLabel(value: string | undefined): string | null {
  const key = showStatusKey(value);
  if (key === null) return null;
  return Object.hasOwn(SHOW_STATUS_LABELS, key)
    ? SHOW_STATUS_LABELS[key as ShowStatusKey]()
    : humanizeCode(key);
}

const MANGA_STATUS_LABELS: Partial<Record<string, MessageKey>> = {
  Ongoing: "web.item.card.mangaStatus.ongoing",
  Completed: "web.item.card.mangaStatus.completed",
  Hiatus: "web.item.card.mangaStatus.hiatus",
  Cancelled: "web.item.card.mangaStatus.cancelled",
  Upcoming: "web.item.card.mangaStatus.upcoming",
};

/** A manga's publication status; the server sends one stable English value per status. */
export function mangaStatusLabel(translate: Translate, status: string): string {
  const key = MANGA_STATUS_LABELS[status];
  return key ? translate(key) : humanizeCode(status);
}
