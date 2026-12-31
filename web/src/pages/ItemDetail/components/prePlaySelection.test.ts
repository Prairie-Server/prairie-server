import { describe, expect, it } from "vitest";
import type { DownloadedSubtitle } from "@/api/types";
import { buildPrePlaySubtitleCandidates } from "./prePlaySelection";

function downloaded(overrides: Partial<DownloadedSubtitle>): DownloadedSubtitle {
  return {
    id: 1,
    language: "en",
    format: "srt",
    provider: "subsource",
    release_name: "Movie.1999.1080p.BluRay Movie.1999.720p.WEB",
    ...overrides,
  } as DownloadedSubtitle;
}

describe("buildPrePlaySubtitleCandidates", () => {
  it("names a downloaded subtitle by its language only", () => {
    const [row] = buildPrePlaySubtitleCandidates([], [downloaded({})]).downloaded;
    expect(row?.languageLabel).toBe("English");
    expect(row?.title).toBeUndefined();
    expect(row?.selection.label).toBe("English");
  });

  it("keeps the short name of an AI subtitle", () => {
    const [row] = buildPrePlaySubtitleCandidates(
      [],
      [downloaded({ provider: "transcribed", release_name: "English (AI transcribed)" })],
    ).downloaded;
    expect(row?.title).toBe("English (AI transcribed)");
    expect(row?.selection.label).toBe("English (AI transcribed)");
  });
});
