import { Switch } from "@/components/ui/switch";
import { useT } from "@/i18n";
import type { WatchTogetherRoomSnapshot } from "@/lib/watchTogether";
import type { WatchTogetherRoomConnectionResult } from "@/player/hooks/useWatchTogetherRoomConnection";
import { Lock } from "lucide-react";

export interface PartyOptionsProps {
  room: WatchTogetherRoomSnapshot;
  sendRoomMessage: WatchTogetherRoomConnectionResult["sendRoomMessage"];
  disabled: boolean;
}

export function PartyOptions({ room, sendRoomMessage, disabled }: PartyOptionsProps) {
  const t = useT();
  const guests = room.guest_control_policy === "guest_play_pause";
  const canSeek = guests && room.guests_can_seek === true;
  const legacy = guests && !canSeek;
  const label = canSeek
    ? t("watchParty.next.sharedControls")
    : legacy
      ? t("watchParty.next.legacy")
      : t("watchParty.next.hostOnly");
  const setGuests = (enabled: boolean) =>
    sendRoomMessage({
      type: "party_options",
      guest_control_policy: enabled ? "guest_play_pause" : "host_only",
      guests_can_seek: enabled,
    });
  if (!room.self_can_manage_room) return <p>{label}</p>;
  return (
    <div className="flex flex-col gap-3">
      <div>
        <label className="flex items-center justify-between gap-3">
          <span>{t("watchParty.next.controls")}</span>
          <Switch
            checked={canSeek}
            disabled={disabled}
            onCheckedChange={setGuests}
            aria-label={t("watchParty.next.sharedControls")}
          />
        </label>
        <p className="mt-1 text-xs opacity-75">{label}</p>
        {legacy ? (
          <button
            type="button"
            className="mt-1 text-xs underline"
            disabled={disabled}
            onClick={() => setGuests(false)}
          >
            <Lock className="me-1.5 inline-block size-[1.15em] align-[-0.15em]" />

            {t("watchParty.next.hostOnly")}
          </button>
        ) : null}
      </div>
      {room.selection_mode === "host_pick" ? (
        <label className="flex items-center justify-between gap-3">
          <span>{t("watchParty.next.auto")}</span>
          <Switch
            checked={room.auto_advance !== false}
            disabled={disabled}
            onCheckedChange={(auto_advance) =>
              sendRoomMessage({ type: "party_options", auto_advance })
            }
          />
        </label>
      ) : null}
    </div>
  );
}
