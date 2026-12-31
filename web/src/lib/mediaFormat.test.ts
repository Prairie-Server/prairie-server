// @vitest-environment node

import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { ENGLISH_APP_LOCALE, setAppLocale } from "./appLocale";
import {
  audioTrackAtmosEvidence,
  audioTrackHasAtmos,
  audioTrackLabel,
  compactHdrSuffix,
  dolbyVisionLabel,
  formatBitrate,
  formatChannels,
  formatCodecLabel,
  formatFileSize,
  formatMbpsFromKbps,
  formatRuntimeMinutes,
  formatSampleRate,
  formatSessionSubtitle,
  mapAudioLabel,
  mentionsAtmos,
  prettyResolution,
  titleOnlyNamesAudioFormat,
} from "./mediaFormat";

beforeEach(() => setAppLocale({ ...ENGLISH_APP_LOCALE, formatLocale: "en-US" }));
afterEach(() => setAppLocale(ENGLISH_APP_LOCALE));

// The scanner stores FFprobe's codec long name as the title of an audio track
// that has no title tag (#4568). Displays drop such a title and show the
// language; a real title, numbers alone included, stays.
describe("titleOnlyNamesAudioFormat", () => {
  it.each([
    ["ATSC A/52B (AC-3, E-AC-3)", true],
    ["PCM 32-bit floating point little-endian", true],
    ["DTS-HD MA 5.1", true],
    ["1", false],
    ["French (France)", false],
    ["", false],
    [undefined, false],
  ])("%j -> %s", (title, want) => {
    expect(titleOnlyNamesAudioFormat(title)).toBe(want);
  });
});

describe("formatCodecLabel", () => {
  it.each([
    ["hevc", "HEVC"],
    [" h264 ", "H.264"],
    ["wmav2", "WMAV2"],
    ["  ", "—"],
    [undefined, "—"],
  ])("%j -> %s", (codec, want) => {
    expect(formatCodecLabel(codec)).toBe(want);
  });

  it("uses the caller's fallback for a missing codec", () => {
    expect(formatCodecLabel(undefined, "Unknown")).toBe("Unknown");
  });
});

describe("Atmos detection", () => {
  it.each([
    ["Dolby Atmos", true],
    ["Atmospheric", false],
    [undefined, false],
  ])("mentionsAtmos(%j) -> %s", (text, want) => {
    expect(mentionsAtmos(text)).toBe(want);
  });

  it.each([
    ["truehd", "Atmos", "TrueHD Atmos"],
    ["eac3", "Atmos", "DD+ Atmos"],
    ["e-ac-3 atmos", undefined, "DD+ Atmos"],
    ["atmos", undefined, "Atmos"],
    // AC-3 cannot carry Atmos, so a title naming its source is not evidence.
    ["ac3", "from TrueHD Atmos", "AC3"],
    ["truehd", undefined, "TrueHD"],
    ["dts-hd", undefined, "DTS-HD"],
    ["dts:x", undefined, "DTS-HD"],
    ["dts", undefined, "DTS"],
    ["eac3", undefined, "EAC3"],
    ["aac", undefined, "AAC"],
    ["flac", undefined, "FLAC"],
    ["opus", undefined, "OPUS"],
  ])("mapAudioLabel(%j, %j) -> %s", (codec, evidence, want) => {
    expect(mapAudioLabel(codec, evidence)).toBe(want);
  });

  it("collects evidence from every field that is set", () => {
    expect(
      audioTrackAtmosEvidence({ profile: "Dolby Atmos", title: "", embedded_title: "Main" }),
    ).toBe("Dolby Atmos Main");
  });

  it("needs a codec that can carry Atmos", () => {
    expect(audioTrackHasAtmos({ title: "Atmos" })).toBe(false);
    expect(audioTrackHasAtmos({ codec: "eac3", profile: "Dolby Atmos" })).toBe(true);
  });

  it("labels a track, or nothing without a codec", () => {
    expect(audioTrackLabel({ codec: "truehd", title: "Atmos 7.1" })).toBe("TrueHD Atmos");
    expect(audioTrackLabel({})).toBe("");
  });
});

describe("formatFileSize", () => {
  it.each([undefined, 0, -1, Number.NaN])("%s has no size", (bytes) => {
    expect(formatFileSize(bytes)).toBe("");
    expect(formatFileSize(bytes, { fallback: "—" })).toBe("—");
  });

  it.each([
    [1.5 * 1024 ** 3, "1.5 GB", "1.5 GiB"],
    [64 * 1024 ** 2, "64.0 MB", "64.0 MiB"],
    [2048, "2.0 KB", "2.0 KiB"],
    [512, "512 B", "512 B"],
  ])("%d -> %s or %s", (bytes, plain, iec) => {
    expect(formatFileSize(bytes)).toBe(plain);
    expect(formatFileSize(bytes, { iecUnits: true })).toBe(iec);
  });

  it("trims a zero decimal only when asked", () => {
    expect(formatFileSize(64 * 1024 ** 2, { trimZeroDecimal: true })).toBe("64 MB");
    expect(formatFileSize(1.5 * 1024 ** 3, { trimZeroDecimal: true })).toBe("1.5 GB");
  });
});

describe("rates and channels", () => {
  it("formats bitrates", () => {
    expect(formatBitrate(1234.6)).toBe("1,235 kbps");
    expect(formatBitrate(0)).toBe("");
    expect(formatBitrate(undefined, "n/a")).toBe("n/a");
    expect(formatMbpsFromKbps(12500)).toBe("12.5 Mbps");
    expect(formatMbpsFromKbps(undefined)).toBe("—");
  });

  it("formats sample rates", () => {
    expect(formatSampleRate(48000)).toBe("48,000 Hz");
    expect(formatSampleRate(undefined)).toBe("");
    expect(formatSampleRate(0, "n/a")).toBe("n/a");
  });

  it.each([
    [undefined, ""],
    [0, ""],
    [-1, ""],
    [8, "7.1"],
    [6, "5.1"],
    [2, "stereo"],
    [4, "4 ch"],
  ])("%s channels -> %j", (count, want) => {
    expect(formatChannels(count)).toBe(want);
  });
});

describe("video labels", () => {
  it("prefixes a Dolby Vision profile once", () => {
    expect(dolbyVisionLabel("Profile 8.1")).toBe("Dolby Vision Profile 8.1");
    expect(dolbyVisionLabel("Dolby Vision Profile 5")).toBe("Dolby Vision Profile 5");
  });

  it.each([
    [undefined, null],
    ["", null],
    [" ", null],
    ["2160p", "4K"],
    ["4k", "4K"],
    ["UHD", "4K"],
    ["4320p", "8K"],
    ["8k", "8K"],
    ["1080P", "1080p"],
    ["sd", "SD"],
  ])("prettyResolution(%j) -> %j", (value, want) => {
    expect(prettyResolution(value)).toBe(want);
  });

  it.each([
    [undefined, null],
    ["DV HDR10+", "DV"],
    ["HDR10+", "HDR10+"],
    ["HDR10", "HDR"],
    ["HLG", "HDR"],
  ])("compactHdrSuffix(%j) -> %j", (value, want) => {
    expect(compactHdrSuffix(value)).toBe(want);
  });
});

describe("formatRuntimeMinutes", () => {
  it.each([
    [0, ""],
    [-1, ""],
    [43, "43m"],
    [163, "2h 43m"],
  ])("%d -> %j", (minutes, want) => {
    expect(formatRuntimeMinutes(minutes)).toBe(want);
  });
});

describe("formatSessionSubtitle", () => {
  it("joins the parts that are known", () => {
    expect(formatSessionSubtitle({ language: "en", codec: "subrip", format: "vtt" })).toBe(
      "EN · SUBRIP · VTT",
    );
    expect(formatSessionSubtitle({})).toBe("");
  });
});
