/**
 * Readable text for a code the server sent and this build has no label for.
 * Known values get a translated label; these are the fallbacks for the rest.
 */

/** A code's words, for use inside a sentence: `retry_after` → `retry after`. */
export function codeWords(value: string): string {
  return value.replace(/_+/g, " ").trim();
}

/** A code as a label of its own: `in_progress` → `In progress`. */
export function humanizeCode(value: string): string {
  const words = codeWords(value);
  return words.charAt(0).toUpperCase() + words.slice(1);
}
