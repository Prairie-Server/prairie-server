// @vitest-environment node

import { describe, expect, it } from "vitest";

import type { MangaChapter } from "@/api/types";
import {
  buildMangaList,
  chapterLabel,
  firstUnreadChapter,
  flattenMangaList,
  prettifyVolumeLabel,
  volumeChapterLabel,
} from "./mangaChapters";

function chapter(partial: Partial<MangaChapter>): MangaChapter {
  return {
    content_id: partial.content_id ?? "c",
    title: partial.title ?? "Chapter",
    chapter_index: partial.chapter_index,
    volume: partial.volume,
    read: partial.read,
  };
}

describe("buildMangaList", () => {
  it("renders a pure-volume series as flat volume units (no nested chapter)", () => {
    const entries = buildMangaList([
      chapter({ content_id: "v1", chapter_index: 1, volume: "v01" }),
      chapter({ content_id: "v2", chapter_index: 2, volume: "v02" }),
    ]);

    expect(entries).toEqual([
      { kind: "volume", chapter: expect.objectContaining({ content_id: "v1" }), label: "Volume 1" },
      { kind: "volume", chapter: expect.objectContaining({ content_id: "v2" }), label: "Volume 2" },
    ]);
  });

  it("renders a pure-chapter series as flat loose chapters ordered by index", () => {
    const entries = buildMangaList([
      chapter({ content_id: "c178", chapter_index: 178, volume: "" }),
      chapter({ content_id: "c179", chapter_index: 179 }),
    ]);

    expect(entries).toEqual([
      {
        kind: "chapter",
        chapter: expect.objectContaining({ content_id: "c178" }),
        label: "Chapter 178",
      },
      {
        kind: "chapter",
        chapter: expect.objectContaining({ content_id: "c179" }),
        label: "Chapter 179",
      },
    ]);
  });

  it("nests only when a single volume holds multiple chapters", () => {
    const entries = buildMangaList([
      chapter({ content_id: "v1-c2", chapter_index: 2, volume: "v01" }),
      chapter({ content_id: "v1-c1", chapter_index: 1, volume: "v01" }),
    ]);

    expect(entries).toHaveLength(1);
    const entry = entries[0];
    expect(entry?.kind).toBe("section");
    if (entry?.kind === "section") {
      expect(entry.label).toBe("Volume 1");
      expect(entry.chapters.map((c) => c.content_id)).toEqual(["v1-c1", "v1-c2"]);
    }
  });

  it("orders all top-level entries by representative index, loose chapters not forced last", () => {
    const entries = buildMangaList([
      chapter({ content_id: "loose-5", chapter_index: 5 }),
      chapter({ content_id: "v-c10", chapter_index: 10, volume: "v02" }),
      chapter({ content_id: "v-c1", chapter_index: 1, volume: "v01" }),
      chapter({ content_id: "loose-3", chapter_index: 3, volume: "" }),
    ]);

    expect(entries.map((e) => e.label)).toEqual(["Volume 1", "Chapter 3", "Chapter 5", "Volume 2"]);
  });

  it("orders a section by its minimum chapter index relative to other entries", () => {
    const entries = buildMangaList([
      chapter({ content_id: "v2-c9", chapter_index: 9, volume: "v02" }),
      chapter({ content_id: "v2-c10", chapter_index: 10, volume: "v02" }),
      chapter({ content_id: "v1", chapter_index: 1, volume: "v01" }),
    ]);

    expect(entries.map((e) => e.label)).toEqual(["Volume 1", "Volume 2"]);
    expect(entries[1]?.kind).toBe("section");
  });

  it("labels a loose chapter without an index by its trimmed title", () => {
    const entries = buildMangaList([chapter({ content_id: "bonus", title: "  Bonus  " })]);

    expect(entries).toEqual([
      {
        kind: "chapter",
        chapter: expect.objectContaining({ content_id: "bonus" }),
        label: "Bonus",
      },
    ]);
  });

  it("places chapters with a null index last within a section", () => {
    const entries = buildMangaList([
      chapter({ content_id: "v1-cNull", volume: "v01" }),
      chapter({ content_id: "v1-c1", chapter_index: 1, volume: "v01" }),
      chapter({ content_id: "v1-c2", chapter_index: 2, volume: "v01" }),
    ]);

    expect(entries[0]?.kind).toBe("section");
    if (entries[0]?.kind === "section") {
      expect(entries[0].chapters.map((c) => c.content_id)).toEqual(["v1-c1", "v1-c2", "v1-cNull"]);
    }
  });
});

describe("volume token normalization", () => {
  it("buckets 'v01' and '1' into the same volume", () => {
    const entries = buildMangaList([
      { content_id: "a", title: "Series v01", chapter_index: 1, volume: "v01" },
      { content_id: "b", title: "Series 1 extras", chapter_index: 2, volume: "1" },
    ]);

    // One section labeled "Volume 1" holding both chapters — not two
    // duplicate top-level entries.
    expect(entries).toHaveLength(1);
    const [entry] = entries;
    if (!entry || entry.kind !== "section") {
      throw new Error(`expected a section entry, got ${JSON.stringify(entry)}`);
    }
    expect(entry.id).toBe("1");
    expect(entry.label).toBe("Volume 1");
    expect(entry.chapters.map((c) => c.content_id)).toEqual(["a", "b"]);
  });

  it("keeps non-numeric tokens distinct", () => {
    const entries = buildMangaList([
      { content_id: "a", title: "Omnibus", chapter_index: 1, volume: "Omnibus" },
      { content_id: "b", title: "v2", chapter_index: 2, volume: "v2" },
    ]);
    expect(entries.map((entry) => entry.label)).toEqual(["Omnibus", "Volume 2"]);
  });
});

describe("labels", () => {
  it("names numeric volumes and leaves other schemes as written", () => {
    expect(prettifyVolumeLabel("13")).toBe("Volume 13");
    expect(prettifyVolumeLabel(" V013 ")).toBe("Volume 13");
    expect(prettifyVolumeLabel(" Omnibus ")).toBe("Omnibus");
    expect(prettifyVolumeLabel("v1.5")).toBe("v1.5");
  });

  it("falls back to a generic name for a chapter without index or title", () => {
    expect(chapterLabel(chapter({ title: "   " }))).toBe("Chapter");
    expect(chapterLabel({ content_id: "c" } as MangaChapter)).toBe("Chapter");
  });

  it("numbers chapter zero and half chapters", () => {
    expect(chapterLabel(chapter({ chapter_index: 0 }))).toBe("Chapter 0");
    expect(chapterLabel(chapter({ chapter_index: 10.5 }))).toBe("Chapter 10.5");
  });

  it("names the volume of a nested chapter", () => {
    expect(volumeChapterLabel("Volume 3", chapter({ chapter_index: 12 }))).toBe(
      "Volume 3 · Chapter 12",
    );
  });
});

describe("chapters without an index", () => {
  it("keep their given order within a volume, and sort that volume last", () => {
    const entries = buildMangaList([
      chapter({ content_id: "x-b", title: "B", volume: "Extras" }),
      chapter({ content_id: "x-a", title: "A", volume: "Extras" }),
      chapter({ content_id: "c1", chapter_index: 1 }),
    ]);

    expect(flattenMangaList(entries).map((flat) => flat.chapter.content_id)).toEqual([
      "c1",
      "x-b",
      "x-a",
    ]);
  });
});

describe("reading order", () => {
  const entries = (read: string[]) =>
    buildMangaList([
      chapter({ content_id: "v2", chapter_index: 3, volume: "v02", read: read.includes("v2") }),
      chapter({ content_id: "v1-2", chapter_index: 2, volume: "v01", read: read.includes("v1-2") }),
      chapter({ content_id: "v1-1", chapter_index: 1, volume: "v01", read: read.includes("v1-1") }),
      chapter({ content_id: "c4", chapter_index: 4, read: read.includes("c4") }),
    ]);

  it("unrolls sections, units and loose chapters with standalone labels", () => {
    expect(flattenMangaList(entries([])).map((flat) => flat.label)).toEqual([
      "Volume 1 · Chapter 1",
      "Volume 1 · Chapter 2",
      "Volume 2",
      "Chapter 4",
    ]);
  });

  it("resumes at the first unread chapter, even when later ones are read", () => {
    expect(firstUnreadChapter(entries([]))?.chapter.content_id).toBe("v1-1");
    expect(firstUnreadChapter(entries(["v1-1", "v2"]))).toEqual({
      chapter: expect.objectContaining({ content_id: "v1-2" }),
      label: "Volume 1 · Chapter 2",
    });
  });

  it("treats a chapter without a read state as unread", () => {
    const unknown = buildMangaList([chapter({ content_id: "c1", chapter_index: 1 })]);
    expect(firstUnreadChapter(unknown)?.chapter.content_id).toBe("c1");
  });

  it("has no resume target when everything is read or the list is empty", () => {
    expect(firstUnreadChapter(entries(["v1-1", "v1-2", "v2", "c4"]))).toBeNull();
    expect(firstUnreadChapter([])).toBeNull();
  });
});
