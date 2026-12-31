import { useId } from "react";

import { SearchableMultiSelect } from "@/components/ui/searchable-select";
import { useT } from "@/i18n";
import { getLanguageName } from "@/lib/languageNames";
import { namedLanguageOptionsFor } from "@/lib/languageOptions";
import { SETTING_KEYS } from "@/lib/settingsContract";

import { SETTINGS_CONTROL_WIDTH, SettingFieldRow } from "./SettingField";

export interface SubtitleDownloadLanguagesFieldProps {
  /** `subtitles.auto_download_languages`: tags joined with commas. */
  value: string;
  onChange: (value: string) => void;
  managedByEnv?: string;
}

/** The languages every video should have a subtitle in. */
export function SubtitleDownloadLanguagesField({
  value,
  onChange,
  managedByEnv,
}: SubtitleDownloadLanguagesFieldProps) {
  const t = useT();
  const pickerId = useId();
  const descriptionId = useId();
  const selected = value.split(",").filter(Boolean);
  const options = namedLanguageOptionsFor(SETTING_KEYS.CATALOG_METADATA_LANGUAGE, null, selected)
    .sort((a, b) => a.label.localeCompare(b.label))
    .map((option) => option.value);

  return (
    <SettingFieldRow
      label={t("web.admin.settings.libraryMetadata.subtitleDownload.languages.label")}
      htmlFor={pickerId}
      description={t("web.admin.settings.libraryMetadata.subtitleDownload.languages.description")}
      descriptionId={descriptionId}
    >
      <div className={SETTINGS_CONTROL_WIDTH}>
        <SearchableMultiSelect
          id={pickerId}
          describedBy={descriptionId}
          options={options}
          value={selected}
          // Sorted, as the server saves it.
          onChange={(languages) => onChange([...new Set(languages)].sort().join(","))}
          getLabel={getLanguageName}
          placeholder={t(
            "web.admin.settings.libraryMetadata.subtitleDownload.languages.placeholder",
          )}
          disabled={managedByEnv != null}
        />
      </div>
    </SettingFieldRow>
  );
}
