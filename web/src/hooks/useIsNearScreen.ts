import { useEffect, useState, type RefObject } from "react";

/**
 * Whether an element is on screen or near it, as it is now: true where the
 * browser cannot tell. While not `enabled` nothing is watched, and the last
 * answer stands.
 */
export function useIsNearScreen(ref: RefObject<Element | null>, enabled = true): boolean {
  const [near, setNear] = useState(() => typeof IntersectionObserver === "undefined");
  useEffect(() => {
    const element = ref.current;
    if (!enabled || !element || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver(
      (entries) => {
        const entry = entries.at(-1);
        if (entry) setNear(entry.isIntersecting);
      },
      { rootMargin: "600px" },
    );
    observer.observe(element);
    return () => observer.disconnect();
  }, [enabled, ref]);
  return near;
}

/** Whether an element has been on screen or near it at least once. */
export function useHasBeenNearScreen(ref: RefObject<Element | null>): boolean {
  const [seen, setSeen] = useState(false);
  const near = useIsNearScreen(ref, !seen);
  if (near && !seen) setSeen(true);
  return near || seen;
}
