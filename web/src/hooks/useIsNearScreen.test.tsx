// @vitest-environment jsdom

import { useRef } from "react";
import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

import { useHasBeenNearScreen } from "./useIsNearScreen";

let report: ((near: boolean) => void) | undefined;

beforeEach(() => {
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      constructor(callback: IntersectionObserverCallback) {
        report = (near) =>
          callback(
            [{ isIntersecting: near } as IntersectionObserverEntry],
            this as unknown as IntersectionObserver,
          );
      }
      observe() {}
      disconnect() {}
    },
  );
});
afterEach(() => vi.unstubAllGlobals());

function Row() {
  const ref = useRef<HTMLDivElement>(null);
  return <div ref={ref}>{useHasBeenNearScreen(ref) ? "seen" : "not yet"}</div>;
}

it("waits for the element to come near the screen, then stays true", () => {
  render(<Row />);
  expect(screen.getByText("not yet")).toBeInTheDocument();
  act(() => report?.(true));
  expect(screen.getByText("seen")).toBeInTheDocument();
  act(() => report?.(false));
  expect(screen.getByText("seen")).toBeInTheDocument();
});
