const preconnectedOrigins = new Set<string>();

/**
 * Warm the connection (DNS + TCP + TLS) to a stream origin as soon as it is
 * known. In distributed deployments the stream URL points at a proxy node the
 * browser has never contacted, and without this the first manifest request
 * pays all the handshakes after the transcode has already started.
 */
export function preconnectToStreamOrigin(streamUrl: string): void {
  if (!streamUrl.startsWith("http://") && !streamUrl.startsWith("https://")) return;
  let origin: string;
  try {
    origin = new URL(streamUrl).origin;
  } catch {
    return;
  }
  if (typeof document === "undefined" || origin === window.location.origin) return;
  if (preconnectedOrigins.has(origin)) return;
  preconnectedOrigins.add(origin);

  const link = document.createElement("link");
  link.rel = "preconnect";
  link.href = origin;
  // hls.js fetches are anonymous-mode CORS requests; the warmed connection
  // is only reused when the preconnect uses the same credentials mode.
  link.crossOrigin = "anonymous";
  document.head.appendChild(link);
}

/**
 * Join an API base (`/api/v1` or an absolute origin) with a server-supplied
 * stream path. Paths that already include `/api/` must not be double-prefixed
 * when `apiBaseUrl` is the relative `/api/v1` mount (legacy responses returned
 * bare `/stream/...` / `/playback/...` and relied on the prefix).
 */
export function joinApiStreamPath(apiBaseUrl: string, streamPath: string): string {
  if (streamPath.startsWith("http://") || streamPath.startsWith("https://")) {
    return streamPath;
  }
  const path = streamPath.startsWith("/") ? streamPath : `/${streamPath}`;
  if (path.startsWith("/api/")) {
    if (apiBaseUrl.startsWith("http://") || apiBaseUrl.startsWith("https://")) {
      return `${apiBaseUrl.replace(/\/+$/, "")}${path}`;
    }
    return path;
  }
  return `${apiBaseUrl.replace(/\/+$/, "")}${path}`;
}

/**
 * Makes a server-issued stream path loadable by a native media element, which
 * cannot set an Authorization header, by appending the access token as a query
 * parameter.
 *
 * Only API-relative paths get the token, and not one whose path already
 * carries the stream grant (see hasPathStreamGrant). An absolute URL names a proxy node
 * origin, which authorizes the request from the signed stream token already in
 * the URL and never reads the login token, so sending it would only hand the
 * viewer's credential to the node.
 *
 * Under protocol v3 the plan's `stream.url` is already fully anchored by the
 * server — the seek position, the stream token, and every other routing
 * decision are baked in. This helper must not add playback semantics of its
 * own; it only carries authentication.
 */
export function buildPlayerStreamUrl(
  apiBaseUrl: string,
  streamPath: string,
  token: string | null,
): string {
  // Absolute distributed URLs and their signed routing stay untouched, and
  // never carry the login token.
  if (streamPath.startsWith("http://") || streamPath.startsWith("https://")) {
    return streamPath;
  }
  // Realtime subtitle events carry domain-relative paths; v2 plans may also
  // replay older local paths. Project only API-local delivery routes.
  streamPath = streamPath.replace(
    /^(?:\/api\/v1)?\/(stream\/|playback\/transcode\/)/,
    "/api/v2/$1",
  );
  // Versioned server paths are relative to the API installation root; the
  // player's configured base already includes the bridge API namespace.
  const apiRoot = /^\/api\/v[12]\//.test(streamPath)
    ? apiBaseUrl.replace(/\/api\/v[12]\/?$/, "")
    : apiBaseUrl;
  const url = `${apiRoot}${streamPath}`;
  return hasPathStreamGrant(streamPath) ? url : appendAccessToken(url, token);
}

// A v3 HLS transcode carries its stream grant in the path,
// /playback/transcode/{session_id}/st/{st}/master.m3u8, so the playlist's
// relative URIs inherit it. The server echoes the manifest request's query
// onto every one of those URIs, and it checks a `token` it is given before
// the grant, so an appended access token would ride on every segment and 401
// them once it expires mid-playback. Without one, the grant alone authorizes
// the session's media while the login session that started playback is active.
const PATH_STREAM_GRANT = /^[^?#]*\/playback\/transcode\/[^/?#]+\/st\/[^/?#]+\//;

function hasPathStreamGrant(streamPath: string): boolean {
  return PATH_STREAM_GRANT.test(streamPath);
}

function appendAccessToken(url: string, token: string | null): string {
  if (!token) {
    return url;
  }
  const query = new URLSearchParams({ token }).toString();
  // The backend stream URL may already carry its own query string (e.g. the
  // `?st=<streamtoken>` reconstruct token for integrated-mode direct/remux).
  // Join with `&` in that case so we don't clobber it into `st=X?token=Y`.
  const separator = url.includes("?") ? "&" : "?";
  return `${url}${separator}${query}`;
}
