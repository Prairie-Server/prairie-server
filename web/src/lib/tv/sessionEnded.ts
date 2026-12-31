/**
 * `tv.session_ended` from the events channel: the server ended one of this
 * profile's live sessions for a reason other than the player's own stop. A
 * hint to stop at once; a player that misses it learns the same from its
 * next heartbeat.
 */
type SessionEndedListener = (sessionId: string, reason: string) => void;
const listeners = new Set<SessionEndedListener>();

export function onTVSessionEnded(listener: SessionEndedListener) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/** Called by the events channel's handler for each such event. */
export function tellTVSessionEnded(sessionId: string, reason: string) {
  for (const listener of listeners) listener(sessionId, reason);
}

/**
 * `tv.session_ending`: one of this profile's live sessions may be ended at
 * `endsAtMs`, for a recording that found every tuner busy. A notice only: the
 * stream may well go on, and nothing else says that it does.
 */
type SessionEndingListener = (sessionId: string, endsAtMs: number) => void;
const endingListeners = new Set<SessionEndingListener>();

export function onTVSessionEnding(listener: SessionEndingListener) {
  endingListeners.add(listener);
  return () => {
    endingListeners.delete(listener);
  };
}

/** Called by the events channel's handler for each such event. */
export function tellTVSessionEnding(sessionId: string, endsAtMs: number) {
  for (const listener of endingListeners) listener(sessionId, endsAtMs);
}
