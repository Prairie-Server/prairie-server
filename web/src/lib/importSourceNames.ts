import { humanizeCode } from "@/lib/humanize";

/** Product names, the same in every language. */
const IMPORT_SOURCE_NAMES: Partial<Record<string, string>> = {
  emby: "Emby",
  jellyfin: "Jellyfin",
  plex: "Plex",
};

export function importSourceName(source: string): string {
  return IMPORT_SOURCE_NAMES[source] ?? humanizeCode(source);
}
