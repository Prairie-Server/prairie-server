import { Search } from "lucide-react";
import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react";

import {
  findAdminTvGuideLineups,
  type AdminTvGuideLineup,
  type AdminTvGuideProvider,
} from "@/api/v2/adminTvLive";
import { readableErrorText } from "@/api/v2/request";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { useT } from "@/i18n";
import { TOUCH_TARGETS } from "@/lib/touchTargets";

import { TvFieldError } from "../tvPresentation";
import { antennaLineup, emptyAddress, guideProviderDraft, type AddressDraft } from "./liveLogic";

const lineupName = (lineup: AdminTvGuideLineup) =>
  [lineup.name || lineup.lineup, lineup.transport, lineup.location].filter(Boolean).join(" · ");

/**
 * A lineup of a guide provider, looked up by postal code. What is chosen
 * becomes the address the guide is read from; for Schedules Direct the sign-in
 * goes with it. Editing anything the lineups were found with drops the choice,
 * so what is saved is always what was looked up.
 */
export function GuideProviderField({
  provider,
  onChange,
  problem,
  inputId,
}: {
  provider: AdminTvGuideProvider;
  onChange: (next: AddressDraft) => void;
  /** Why the draft, or the server's answer to it, cannot be used. */
  problem?: string;
  /** The first field to fill in, for the form to focus. */
  inputId: string;
}) {
  const t = useT();
  const id = useId();
  const errorId = useId();
  const signsIn = provider === "schedulesDirect";
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [country, setCountry] = useState("USA");
  const [postalCode, setPostalCode] = useState("");
  const [lineups, setLineups] = useState<AdminTvGuideLineup[] | null>(null);
  // Lineups can share an id, so one is chosen by its place in the list.
  const [chosen, setChosen] = useState("");
  const [looking, setLooking] = useState(false);
  const [failure, setFailure] = useState("");
  const lookup = useRef<AbortController | null>(null);
  useEffect(() => () => lookup.current?.abort(), []);

  const query = {
    provider,
    username: username.trim(),
    password,
    country: country.trim().toUpperCase(),
    postalCode: postalCode.trim(),
  };
  const ready =
    query.country !== "" &&
    query.postalCode !== "" &&
    (!signsIn || (query.username !== "" && password !== ""));

  function edit(set: (value: string) => void, value: string) {
    lookup.current?.abort();
    lookup.current = null;
    set(value);
    setLooking(false);
    setLineups(null);
    setChosen("");
    setFailure("");
    onChange(emptyAddress(provider));
  }

  function choose(items: AdminTvGuideLineup[], index: number) {
    const lineup = items[index];
    if (!lineup) return;
    setChosen(String(index));
    onChange(guideProviderDraft(query, lineup));
  }

  async function find() {
    if (!ready || looking) return;
    const abort = new AbortController();
    lookup.current = abort;
    setLooking(true);
    setFailure("");
    try {
      const items = await findAdminTvGuideLineups(query, abort.signal);
      if (abort.signal.aborted) return;
      setLineups(items);
      choose(items, antennaLineup(items));
    } catch (error) {
      if (abort.signal.aborted) return;
      setFailure(readableErrorText(error, t("web.admin.tv.live.provider.lookupFailed")));
    } finally {
      if (!abort.signal.aborted) setLooking(false);
    }
  }

  // Enter looks the lineups up; until one is chosen there is nothing to save.
  function onKeyDown(event: KeyboardEvent) {
    if (event.key !== "Enter" || chosen) return;
    event.preventDefault();
    void find();
  }

  const shown = failure || problem;
  return (
    <div className="space-y-3">
      <p className="text-muted-foreground text-xs">
        {t(
          signsIn
            ? "web.admin.tv.live.provider.schedulesDirectHelp"
            : "web.admin.tv.live.provider.gracenoteHelp",
        )}
      </p>
      <div className="grid max-w-xl gap-3 sm:grid-cols-2">
        {signsIn ? (
          <>
            <div className="space-y-1.5">
              <Label htmlFor={inputId}>{t("web.admin.tv.live.provider.username")}</Label>
              <Input
                id={inputId}
                dir="ltr"
                autoComplete="off"
                spellCheck={false}
                value={username}
                aria-describedby={shown ? errorId : undefined}
                onKeyDown={onKeyDown}
                onChange={(event) => edit(setUsername, event.target.value)}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor={`${id}-password`}>{t("web.admin.tv.live.provider.password")}</Label>
              <Input
                id={`${id}-password`}
                dir="ltr"
                type="password"
                autoComplete="new-password"
                value={password}
                onKeyDown={onKeyDown}
                onChange={(event) => edit(setPassword, event.target.value)}
              />
            </div>
          </>
        ) : null}
        <div className="space-y-1.5">
          <Label htmlFor={`${id}-country`}>{t("web.admin.tv.live.provider.country")}</Label>
          <Input
            id={`${id}-country`}
            dir="ltr"
            autoComplete="off"
            spellCheck={false}
            maxLength={3}
            value={country}
            aria-describedby={`${id}-country-help`}
            onKeyDown={onKeyDown}
            onChange={(event) => edit(setCountry, event.target.value)}
          />
          <p id={`${id}-country-help`} className="text-muted-foreground text-xs">
            {t("web.admin.tv.live.provider.countryHelp")}
          </p>
        </div>
        <div className="space-y-1.5">
          <Label htmlFor={signsIn ? `${id}-postal` : inputId}>
            {t("web.admin.tv.live.provider.postalCode")}
          </Label>
          <Input
            id={signsIn ? `${id}-postal` : inputId}
            dir="ltr"
            autoComplete="off"
            spellCheck={false}
            value={postalCode}
            aria-describedby={!signsIn && shown ? errorId : undefined}
            onKeyDown={onKeyDown}
            onChange={(event) => edit(setPostalCode, event.target.value)}
          />
        </div>
      </div>
      <Button
        type="button"
        variant="outline"
        size="sm"
        disabled={!ready || looking}
        aria-busy={looking}
        onClick={() => void find()}
      >
        <Search />
        {t("web.admin.tv.live.provider.findLineups")}
      </Button>
      <div role="status">
        {lineups?.length === 0 ? (
          <p className="text-muted-foreground text-sm">
            {t("web.admin.tv.live.provider.noLineups")}
          </p>
        ) : null}
      </div>
      {lineups && lineups.length > 0 ? (
        <div className="max-w-xl space-y-1.5">
          <Label htmlFor={`${id}-lineup`}>{t("web.admin.tv.live.provider.lineup")}</Label>
          <Select value={chosen} onValueChange={(value) => choose(lineups, Number(value))}>
            <SelectTrigger id={`${id}-lineup`} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent className={TOUCH_TARGETS}>
              {lineups.map((lineup, index) => (
                <SelectItem key={index} value={String(index)}>
                  {lineupName(lineup)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      ) : null}
      <TvFieldError id={errorId}>{shown}</TvFieldError>
    </div>
  );
}
