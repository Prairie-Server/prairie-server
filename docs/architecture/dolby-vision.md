# Dolby Vision playback

Status: Profile 7/8.x strips implemented; Profile 5 → HDR10 designed (second PR).

Prairie keeps Dolby Vision (DV) releases in the library and decides per client
how to deliver them. This document records which route each DV profile takes
for a client without Dolby Vision, why, and what the server needs to run it.
The planner rules themselves live in `playback-protocol-v3.md` (Dolby Vision
rules, transformation table, executor probes); this page is the summary and
the design record.

## Decision table

A client that reports Dolby Vision support for the source's profile gets the
stream untouched (direct play or copy remux). Otherwise:

| Source | DOVI `bl_signal_compatibility_id` | Client shows | Route | Transformation |
| --- | --- | --- | --- | --- |
| Profile 7 (single track, BL+EL+RPU) | 6 | HDR10 | strip RPUs and EL, copy HDR10 base | `server_dv7_to_hdr10` |
| Profile 7 | 6 | DV 8.1 | rewrite RPUs to 8.1, drop EL | `server_dv7_to_dv81` / `client_dv7_to_dv81` |
| Profile 8.1 | 1 | HDR10 | strip RPUs, copy HDR10 base | `server_dv7_to_hdr10` |
| Profile 8.4 | 4 | HLG | strip RPUs, copy HLG base | `server_dv8_to_base_layer` |
| Profile 8.2 | 2 | SDR | strip RPUs, copy SDR base | `server_dv8_to_base_layer` |
| Profile 8.x, any other id | — | — | no strip (fails closed); transcode | — |
| Profile 5 (IPT-PQ-c2, no compatible base) | 0 | SDR only | full transcode, RPU tone-map to BT.709 | `hdr_to_sdr_tonemap` (`dolby_vision` source kind) |
| Profile 5 | 0 | HDR10 | full transcode, RPU reshaping to PQ BT.2020 (`tonemap_cuda` + `hevc_nvenc` Main 10) | `server_dv5_to_hdr10` |

A strip never re-encodes: the copy runs `DV7ToHDR10BitstreamFilter`
(`dovi_rpu=strip=1,filter_units=remove_types=63`). The enhancement-layer
removal is a no-op on single-layer Profile 8.

Library mix at the time of writing (prod catalog): 229 Profile 8.1, 95 Profile
5, 1 Profile 7. No 8.2 or 8.4 files yet; those come mostly from broadcast and
phone captures.

### Why 8.4 and 8.2 get their own transformation

`server_dv7_to_hdr10` validates the claims `hdr10_base_layer_preserved` and
promises the `hdr10` range, which is false for an HLG or SDR base. Reusing it
would let a client accept an HDR10 plan that delivers HLG. So
`server_dv8_to_base_layer` (recipe 1) runs the same filter chain but claims
`dolby_vision_metadata_removed` and `dolby_vision_base_layer_preserved`, and
the plan's `EffectiveRecipe.DynamicRange` and `Claims.Video` name the real base
range (`hlg` or `sdr`). The strip is offered only when the active output shows
that range: HLG needs `clientSupportsHLGV3`, SDR needs nothing. Executors that
predate the name simply do not advertise it, so mixed clusters plan safely.

### HLS `VIDEO-RANGE`

A copy remux's variant takes `VIDEO-RANGE` from the source's scanned
transfer. Before this change, an untagged track copied through the strip filter
was always called `PQ`, which is wrong for an untagged 8.4 or 8.2 base. The
handler now takes the range from the plan for `server_dv8_to_base_layer`:
`HLG` for an HLG base, no attribute (SDR) for an SDR base.

### Jellyfin compatibility layer

`internal/jellycompat` offers only the HDR10 strip (Profile 7 and 8.1). Jellyfin
clients for 8.4/8.2 sources keep transcoding. Adding the base-layer strip there
is a follow-up; it needs the compat stream URL to carry the recipe name and the
range.

## Profile 5 → HDR10

Profile 5 has no backward-compatible base layer: the pixels are IPT-PQ-c2 and
only the RPU's reshaping and color matrices turn them into viewable video.
A strip is impossible, so the only routes are tone-mapping to SDR (today) or
reshaping to HDR10 PQ. HDR clients — including the 8K Tizen TV — currently get
SDR for every Profile 5 title. The planner decision uses the client's reported
HDR10 support: HDR10 for HDR clients, SDR (existing tone-map) otherwise.

### Executors (both verified)

Two GPU routes exist on the NVIDIA nodes. The native CUDA route is the one
built: it keeps decode, reshaping and encode on the GPU and needs no Vulkan
setup. The libplacebo route is verified but deferred: it is the fallback for
nodes where `tonemap_cuda` is missing and the route a future Intel/AMD Vulkan
node would use, and it needs the image change described below first.
`prairie_tonemap_cuda` cannot serve here: it writes only 8-bit `nv12`/`yuv420p`.

**Native NVIDIA (CUDA):**

```
ffmpeg -hwaccel cuda -hwaccel_output_format cuda -i IN \
  -vf "tonemap_cuda=apply_dovi=1:transfer=smpte2084:primaries=bt2020:matrix=bt2020:format=p010:tonemap=bt2390" \
  -c:v hevc_nvenc -profile:v main10 \
  -color_trc smpte2084 -color_primaries bt2020 -colorspace bt2020nc -color_range tv ...
```

**libplacebo (Vulkan):**

```
ffmpeg -init_hw_device vulkan=vk -filter_hw_device vk -i IN \
  -vf "hwupload,libplacebo=w=W:h=-2:apply_dolbyvision=1:color_trc=smpte2084:\
color_primaries=bt2020:colorspace=bt2020nc:range=tv:format=p010le:tonemapping=auto,\
hwdownload,format=p010le" \
  -c:v hevc_nvenc -profile:v main10 \
  -color_trc smpte2084 -color_primaries bt2020 -colorspace bt2020nc -color_range tv ...
```

With Vulkan hardware decode (`-hwaccel vulkan -hwaccel_output_format vulkan`)
the `hwupload` step goes away and 4K decode leaves the CPU.

### Probe results (2026-12-14, glados-01, RTX 4070 Ti, driver 610.43.02)

Run inside the prod pod at `nice -n 19` on 2–5 s clips of a Profile 5 WEB-DL:

- Both routes: HEVC Main 10, `yuv420p10le`, BT.2020 / SMPTE 2084 tags, no
  DOVI side data.
- Native CUDA: 5 s of 4K (120 frames) in 9 s wall time, including startup, at
  nice 19 next to live prod load. Mean U/V ≈504.3/514.7, Y ≈212.7: the same
  reshaped result as libplacebo. `tonemap_cuda` refuses `apply_dovi=0` for a
  PQ → PQ graph (`EINVAL`), which does not matter because this route always
  applies the RPU. Throughput must be measured on an idle GPU before B ships.
- `apply_dolbyvision=1` versus `=0` on the same frames: mean U/V moves from
  ≈515.7/524 (the IPT tint of the raw base) to ≈505.4/515.6, near neutral, and
  mean Y drops from ≈234 to ≈214. The RPU reshaping is applied.
- Software decode of 4K HEVC dominated the first run (12 s for 2 s of 1080p
  output). A second run with Vulkan hardware decode produced 120 frames of 4K
  output cleanly; its speed was not measured and must be before B ships.

### Runtime requirement for the libplacebo route: Vulkan ICD

The CUDA route needs nothing new. For libplacebo, Vulkan fails in the shipped
image: `/etc/vulkan/icd.d/nvidia_icd.json` names
`libGLX_nvidia.so.0`, which cannot create an instance headless
(`VK_ERROR_INCOMPATIBLE_DRIVER`). An ICD manifest pointing at
`libEGL_nvidia.so.0` works:

```json
{"file_format_version":"1.0.1","ICD":{"library_path":"libEGL_nvidia.so.0","api_version":"1.4.341"}}
```

The image must ship that manifest (or set `VK_DRIVER_FILES` /
`VK_ICD_FILENAMES` to it) and the pod must keep `NVIDIA_DRIVER_CAPABILITIES`
including `graphics` (prod uses `all`). Without it the transformation is simply
not advertised.

### Implementation

- Transformation `server_dv5_to_hdr10`, recipe 1, executor `server`, promised
  range `hdr10`, claims `dolby_vision_metadata_removed`,
  `dolby_vision_reshaped_to_pq`, `hdr10_output`.
- Executor probe (`tonemap.Probe`, mode `dolby_vision_pq`): `tonemap_cuda`
  present and a bounded one-frame Profile 5 fixture through CUDA upload →
  `tonemap_cuda=apply_dovi=1` PQ p010 → `hevc_nvenc` Main 10 succeeds on every
  configured device. The probe is optional: a failure only withholds the
  capability. A node without it does not advertise the transformation, and the
  executor (`ResolveDolbyVisionPQExecutor`) refuses a frozen recipe that asks
  for it. The libplacebo route is not probed yet.
- Planner (`dv5ToHDR10EligibleV3`): a Profile 5 source, a policy that allows
  hardware, no subtitle burn-in, the registry advertises the transformation, and
  an active output that reports HDR10 and an HEVC Main 10 decoder → transcode
  to HEVC with `server_dv5_to_hdr10`, ahead of the SDR tone-map. Otherwise the
  existing SDR tone-map path is unchanged, and the H.264 fallback in the replan
  chain always tone-maps to SDR.
- The plan, recipe card, stream token (`dvpq`), node recipe and rehome request
  carry the flag. The executable recipe is version 7; an older version, a
  non-HEVC target, any tone-map field or burn-in makes it invalid.
- HLS `VIDEO-RANGE=PQ` for the transcode variant.

### Known limits

- **Level-bound HEVC decoders.** No `-level:v` is pinned on the encode, so an
  output that lists HEVC decoder levels is not offered the HEVC Main 10 route
  and falls back to SDR, like the existing HEVC SDR route. If the Tizen TV
  reports levels, Profile 5 titles stay SDR there until a level is pinned.
- **No static metadata.** NVENC writes BT.2020 / PQ color tags but no HDR10
  mastering display or MaxCLL/MaxFALL SEI. Players fall back to their defaults
  (usually 1000 nit). Computing MaxCLL from the RPU is a follow-up.
- **Rolling upgrade.** A binary from before this change ignores the flag. Only
  nodes that pass the new probe advertise the transformation, rehome validates
  node advertisements, the version 7 recipe is refused by older readers, and the
  node recipe store wraps every DV5 card in its own envelope (version 3, audio
  fields included) that older readers reject. The stream token's `dvpq` claim
  has no such guard: an older API instance that reconstructs from a token
  during a deploy would encode the P5 stream as plain HEVC until it is
  replaced.
- **Remote start.** The node resolves the DV PQ executor on a fresh start as
  well as on reconstruction, so a node whose probe no longer passes answers
  with the tone-map executor-unavailable error, not a generic failure.
- **Source revision.** Unlike the tone-map recipes, the DV PQ recipe does not
  freeze `ToneMapSourceRevision` or require a source preflight. A source file
  replaced mid-session is re-encoded under the old plan on restart. The P5
  check is a property of the stream, so a replacement that is not P5 still runs
  the reshape; pinning the revision is a follow-up.
- **Throughput.** Measured only at nice 19 next to prod load (5 s of 4K in 9 s).
  It must be measured on an idle GPU before relying on it for many streams.
