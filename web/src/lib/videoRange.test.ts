import { describe, expect, it } from "vitest";

import { videoRangeLabel } from "./videoRange";

describe("videoRangeLabel", () => {
  it("returns empty for SDR / unprobed", () => {
    expect(videoRangeLabel({ hdr: false })).toBe("");
    expect(videoRangeLabel({ hdr: false, video_tracks: [{}] })).toBe("");
  });

  it("falls back to generic HDR from the bare boolean", () => {
    expect(videoRangeLabel({ hdr: true })).toBe("HDR");
    expect(videoRangeLabel({ hdr: true, video_tracks: [{}] })).toBe("HDR");
  });

  it("detects Dolby Vision from the dolby_vision string", () => {
    expect(videoRangeLabel({ hdr: true, video_tracks: [{ dolby_vision: "Profile 5" }] })).toBe(
      "DV",
    );
  });

  it("detects Dolby Vision from dv_profile alone", () => {
    expect(videoRangeLabel({ hdr: true, video_tracks: [{ dv_profile: 8 }] })).toBe("DV");
  });

  it("detects Dolby Vision from a DOVI video_range_type", () => {
    expect(
      videoRangeLabel({ hdr: true, video_tracks: [{ video_range_type: "DOVIWithSDR" }] }),
    ).toBe("DV");
  });

  it("combines DV with HDR10 base-layer compatibility", () => {
    expect(
      videoRangeLabel({
        hdr: true,
        video_tracks: [{ dolby_vision: "Profile 8", video_range_type: "DOVIWithHDR10" }],
      }),
    ).toBe("DV HDR10");
    expect(
      videoRangeLabel({
        hdr: true,
        video_tracks: [{ dolby_vision: "Profile 7", color_transfer: "smpte2084" }],
      }),
    ).toBe("DV HDR10");
  });

  it("combines DV with HLG compatibility", () => {
    expect(
      videoRangeLabel({ hdr: true, video_tracks: [{ video_range_type: "DOVIWithHLG" }] }),
    ).toBe("DV HLG");
  });

  it("labels HDR10+ from the flag or range type", () => {
    expect(videoRangeLabel({ hdr: true, video_tracks: [{ hdr10_plus: true }] })).toBe("HDR10+");
    expect(videoRangeLabel({ hdr: true, video_tracks: [{ video_range_type: "HDR10Plus" }] })).toBe(
      "HDR10+",
    );
    expect(
      videoRangeLabel({
        hdr: true,
        video_tracks: [{ video_range_type: "DOVIWithELHDR10Plus" }],
      }),
    ).toBe("DV HDR10+");
  });

  it("labels HDR10 and HLG from video_range_type or color_transfer", () => {
    expect(videoRangeLabel({ hdr: true, video_tracks: [{ video_range_type: "HDR10" }] })).toBe(
      "HDR10",
    );
    expect(videoRangeLabel({ hdr: true, video_tracks: [{ color_transfer: "smpte2084" }] })).toBe(
      "HDR10",
    );
    expect(videoRangeLabel({ hdr: true, video_tracks: [{ video_range_type: "HLG" }] })).toBe("HLG");
    expect(videoRangeLabel({ hdr: true, video_tracks: [{ color_transfer: "arib-std-b67" }] })).toBe(
      "HLG",
    );
  });

  it("combines DV with the HDR10+ flag", () => {
    expect(
      videoRangeLabel({ video_tracks: [{ dolby_vision: "Profile 8", hdr10_plus: true }] }),
    ).toBe("DV HDR10+");
  });

  it("does not take a blank Dolby Vision string or profile 0 as Dolby Vision", () => {
    expect(videoRangeLabel({ video_tracks: [{ dolby_vision: "  ", dv_profile: 0 }] })).toBe("");
  });

  it("combines what several tracks report, keeping the first HDR type", () => {
    expect(
      videoRangeLabel({
        video_tracks: [
          { video_range_type: "HDR10" },
          { video_range_type: "HLG" },
          { dv_profile: 7 },
        ],
      }),
    ).toBe("DV HDR10");
  });
});
