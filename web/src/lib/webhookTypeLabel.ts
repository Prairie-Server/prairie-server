import type { Translate } from "@/i18n";
import { humanizeCode } from "@/lib/humanize";

// A product name, not a word to translate.
const DISCORD = "Discord";

export function webhookTypeLabel(t: Translate, type: string): string {
  if (type === "discord") return DISCORD;
  if (type === "generic") return t("web.settings.notifications.webhooks.typeGeneric");
  return humanizeCode(type);
}
