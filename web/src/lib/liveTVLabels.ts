import type { MessageKey, Translate } from "@/i18n";
import { humanizeCode } from "@/lib/humanize";

const TUNER_STATUS: Partial<Record<string, MessageKey>> = {
  pending: "web.livetv.tunerStatus.pending",
  discovered: "web.livetv.tunerStatus.discovered",
  ready: "web.livetv.tunerStatus.ready",
  error: "web.livetv.tunerStatus.error",
};

const GUIDE_SOURCE_STATUS: Partial<Record<string, MessageKey>> = {
  idle: "web.livetv.guideSourceStatus.idle",
  ready: "web.livetv.guideSourceStatus.ready",
  error: "web.livetv.guideSourceStatus.error",
};

const RECORDING_STATUS: Partial<Record<string, MessageKey>> = {
  scheduled: "web.livetv.recordingStatus.scheduled",
  recording: "web.livetv.recordingStatus.recording",
  completed: "web.livetv.recordingStatus.completed",
  failed: "web.livetv.recordingStatus.failed",
  cancelled: "web.livetv.recordingStatus.cancelled",
};

// A service name, not a word to translate.
const SCHEDULES_DIRECT = "Schedules Direct";

function label(labels: Partial<Record<string, MessageKey>>, t: Translate, value: string): string {
  const key = labels[value];
  return key ? t(key) : humanizeCode(value);
}

export function tunerStatusLabel(t: Translate, status: string): string {
  return label(TUNER_STATUS, t, status);
}

export function guideSourceStatusLabel(t: Translate, status: string): string {
  return label(GUIDE_SOURCE_STATUS, t, status);
}

export function recordingStatusLabel(t: Translate, status: string): string {
  return label(RECORDING_STATUS, t, status);
}

export function guideSourceTypeLabel(t: Translate, type: string): string {
  if (type === "schedules_direct") return SCHEDULES_DIRECT;
  if (type === "xml_sync") return t("web.livetv.guideSourceType.xmlSync");
  return humanizeCode(type);
}
