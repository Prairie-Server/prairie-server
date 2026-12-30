import { useEffect, useState } from "react";
import type HlsType from "hls.js";
import { buildPlaybackInfoSections, type RuntimePlaybackStats } from "../playback-info";
import {
  formatPlaybackEventTime,
  type PlaybackEventEntry,
  type PlaybackEventLog,
} from "../playback-events";
import type { DiskBufferContents } from "../diskBuffer";
import type { BrowserEngineOutput } from "../engine";
import type { PlanV3 } from "../protocol-v3";
import type { PlayerAudioTrack, PlayerFileVersion } from "../types";
import { useAppLanguage } from "@/i18n";
import { PlaybackInfoPanel } from "./PlaybackInfoPanel";

interface PlaybackInfoOverlayProps {
  videoRef: React.RefObject<HTMLVideoElement | null>;
  containerRef: React.RefObject<HTMLDivElement | null>;
  streamUrl: string;
  /** The route the server chose, and the only description of what is on the wire. */
  plan: PlanV3;
  currentSourceVersion?: PlayerFileVersion;
  requestedVersion?: PlayerFileVersion;
  activeAudioTrack?: PlayerAudioTrack;
  qualityPreference?: string;
  hlsRef?: React.RefObject<HlsType | null>;
  /** Recent player events, recorded whether or not the overlay is open. */
  eventLog?: PlaybackEventLog;
  /** True while the browser decode engine plays the stream. */
  browserEngine?: boolean;
  browserOutput?: BrowserEngineOutput;
  diskBuffered?: DiskBufferContents | null;
  onClose: () => void;
}

export function PlaybackInfoOverlay({
  videoRef,
  containerRef,
  streamUrl,
  plan,
  currentSourceVersion,
  requestedVersion,
  activeAudioTrack,
  qualityPreference,
  hlsRef,
  eventLog,
  browserEngine = false,
  browserOutput,
  diskBuffered,
  onClose,
}: PlaybackInfoOverlayProps) {
  useAppLanguage();
  const [runtimeStats, setRuntimeStats] = useState<RuntimePlaybackStats>({});
  const [events, setEvents] = useState<PlaybackEventEntry[]>(() => eventLog?.snapshot() ?? []);

  // Poll runtime stats every second.
  useEffect(() => {
    function collect() {
      const video = videoRef.current;
      const container = containerRef.current;
      if (!video) return;

      const quality = (
        video as HTMLVideoElement & {
          getVideoPlaybackQuality?: () => VideoPlaybackQuality;
        }
      ).getVideoPlaybackQuality?.();

      const bandwidth = hlsRef?.current?.bandwidthEstimate;
      setRuntimeStats({
        playerWidth: container?.clientWidth,
        playerHeight: container?.clientHeight,
        videoWidth: video.videoWidth || undefined,
        videoHeight: video.videoHeight || undefined,
        droppedFrames: quality?.droppedVideoFrames ?? null,
        corruptedFrames: quality?.corruptedVideoFrames ?? null,
        bufferAheadSeconds: bufferAhead(video),
        bandwidthEstimateKbps:
          Number.isFinite(bandwidth) && bandwidth != null && bandwidth > 0
            ? Math.round(bandwidth / 1000)
            : undefined,
        currentTime: video.currentTime,
      });
      if (eventLog) setEvents(eventLog.snapshot());
    }

    collect();
    const id = setInterval(collect, 1000);
    return () => clearInterval(id);
  }, [videoRef, containerRef, hlsRef, eventLog]);

  // Rebuilt on every render: the stats change every second anyway, and the
  // rows follow a language change.
  const sections = buildPlaybackInfoSections({
    streamUrl,
    plan,
    currentSourceVersion,
    requestedVersion,
    runtimeStats,
    activeAudioTrack,
    qualityPreference,
    browserEngine,
    browserOutput,
    diskBuffered,
  });

  return (
    <PlaybackInfoPanel
      sections={sections}
      onClose={onClose}
      className="max-h-[max(10rem,calc(100%-14rem))] w-[min(20rem,calc(100vw-2rem))]"
    >
      {eventLog && (
        <div className="mt-3">
          <div className="mb-1 text-xs font-semibold tracking-wider text-white/50 uppercase">
            Recent events
          </div>
          {events.length === 0 ? (
            <div className="py-0.5 text-white/60">None yet</div>
          ) : (
            <ol aria-label="Recent player events">
              {[...events].reverse().map((entry, index) => (
                <li key={`${entry.at}-${index}`} className="flex gap-3 py-0.5">
                  <span className="shrink-0 font-mono text-xs leading-5 text-white/50">
                    {formatPlaybackEventTime(entry.at)}
                  </span>
                  <span className="break-words text-white/90">{entry.message}</span>
                </li>
              ))}
            </ol>
          )}
        </div>
      )}
    </PlaybackInfoPanel>
  );
}

function bufferAhead(video: HTMLVideoElement): number | undefined {
  const { buffered, currentTime } = video;
  for (let index = 0; index < buffered.length; index++) {
    if (buffered.start(index) <= currentTime + 0.25 && currentTime <= buffered.end(index)) {
      return Math.max(0, buffered.end(index) - currentTime);
    }
  }
  return buffered.length ? 0 : undefined;
}
