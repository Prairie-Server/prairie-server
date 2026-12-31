import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import type { ItemVideo } from "@/api/types";
import { v2 } from "@/api/v2/request";
import { extraKindLabel } from "@/lib/extraKinds";
import { useT } from "@/i18n";

interface TrailerModalProps {
  video: ItemVideo | null;
  /** The library title the video belongs to; needed to play a downloaded copy. */
  contentId?: string;
  onOpenChange: (open: boolean) => void;
}

/**
 * Plays a provider video (YouTube only for now): the server's downloaded copy
 * when there is one, otherwise a privacy-enhanced embed. Rendered open whenever
 * `video` is set; closes via the dialog primitive's backdrop/Escape/close-button
 * behavior.
 */
export default function TrailerModal({ video, contentId, onOpenChange }: TrailerModalProps) {
  const t = useT();
  const title = video?.name || (video ? extraKindLabel(video.kind) : "");

  return (
    <Dialog open={video !== null} onOpenChange={onOpenChange}>
      <DialogContent className="gap-0 overflow-hidden border-none bg-black p-0 sm:max-w-4xl">
        <DialogTitle className="sr-only">{title}</DialogTitle>
        <DialogDescription className="sr-only">
          {t("web.detail.trailers.playerDescription")}
        </DialogDescription>
        {video &&
          (contentId && video.downloaded ? (
            <DownloadedTrailer
              key={video.site_key}
              contentId={contentId}
              siteKey={video.site_key}
              title={title}
            />
          ) : (
            <YouTubeTrailer siteKey={video.site_key} title={title} />
          ))}
      </DialogContent>
    </Dialog>
  );
}

function YouTubeTrailer({ siteKey, title }: { siteKey: string; title: string }) {
  return (
    <iframe
      src={`https://www.youtube-nocookie.com/embed/${siteKey}?autoplay=1`}
      allow="autoplay; encrypted-media; fullscreen"
      title={title}
      className="aspect-video w-full"
    />
  );
}

/** Plays the server's copy, and streams from YouTube when that copy can't be played. */
function DownloadedTrailer({
  contentId,
  siteKey,
  title,
}: {
  contentId: string;
  siteKey: string;
  title: string;
}) {
  const [failed, setFailed] = useState(false);
  // The URL is short-lived, so each opening asks for its own.
  const playback = useQuery({
    queryKey: ["trailer-playback", contentId, siteKey],
    queryFn: ({ signal }) =>
      v2("POST /api/v2/catalog/items/{id}/videos/{site_key}/playback", {
        path: { id: contentId, site_key: siteKey },
        signal,
      }),
    retry: false,
    gcTime: 0,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
  });

  if (failed || playback.isError) return <YouTubeTrailer siteKey={siteKey} title={title} />;
  if (!playback.data) return <div className="aspect-video w-full" />;
  return (
    <video
      src={playback.data.url}
      controls
      autoPlay
      playsInline
      aria-label={title}
      className="aspect-video w-full"
      onError={() => setFailed(true)}
    />
  );
}
