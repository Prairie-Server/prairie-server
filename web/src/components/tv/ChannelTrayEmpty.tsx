import { useT, type MessageKey } from "@/i18n";
import { type LucideIcon, X, RefreshCw } from "lucide-react";

/**
 * The channel list with no row to show: what is the matter, and the way out.
 * A search can be cleared, also one the server refused; a read that failed
 * can be made again.
 */
export function ChannelTrayEmpty({
  text,
  onClearSearch,
  onRetry,
}: {
  text: MessageKey;
  onClearSearch?: () => void;
  onRetry?: () => void;
}) {
  const t = useT();
  const action = (Icon: LucideIcon, label: MessageKey, onClick: () => void) => (
    <button
      type="button"
      className="ms-2 rounded-lg bg-[var(--hud-hover)] px-3 py-2 font-semibold text-[var(--hud-paper)]"
      onClick={onClick}
    >
      <Icon className="me-1.5 inline-block size-[1.15em] align-[-0.15em]" aria-hidden="true" />
      {t(label)}
    </button>
  );
  return (
    <p role="status" className="px-5 py-8 text-center text-sm text-[var(--hud-ash)]">
      {t(text)}
      {onClearSearch ? action(X, "web.tv.search.clear", onClearSearch) : null}
      {onRetry ? action(RefreshCw, "common.tryAgain", onRetry) : null}
    </p>
  );
}
