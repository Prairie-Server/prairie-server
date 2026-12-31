import type { EmblaCarouselType, EmblaPluginType } from "embla-carousel";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  CAROUSEL_RESIZE_SETTLE_DELAY_MS,
  createCarouselResizeController,
  getCarouselEmblaOptions,
  getCarouselWheelGestureOptions,
  wheelGesturesForDirection,
} from "./carouselEmbla";

describe("carouselEmbla", () => {
  describe("resize controller", () => {
    beforeEach(() => vi.useFakeTimers());
    afterEach(() => vi.useRealTimers());

    function createApi() {
      const container = document.createElement("div");
      const reInit = vi.fn();
      const api = {
        containerNode: () => container,
        reInit,
      } as unknown as EmblaCarouselType;
      return { api, container, reInit };
    }

    function resizeEntry(target: Element, width = 0): ResizeObserverEntry {
      return {
        target,
        contentRect: { width },
      } as ResizeObserverEntry;
    }

    it("coalesces continuous container resizing into one settled reInit", () => {
      const controller = createCarouselResizeController();
      const { api, container, reInit } = createApi();

      expect(controller.watchResize(api, [resizeEntry(container, 900)])).toBe(true);
      vi.advanceTimersByTime(CAROUSEL_RESIZE_SETTLE_DELAY_MS);
      expect(reInit).not.toHaveBeenCalled();

      expect(controller.watchResize(api, [resizeEntry(container, 860)])).toBe(false);
      vi.advanceTimersByTime(CAROUSEL_RESIZE_SETTLE_DELAY_MS - 20);
      expect(controller.watchResize(api, [resizeEntry(container, 820)])).toBe(false);
      vi.advanceTimersByTime(CAROUSEL_RESIZE_SETTLE_DELAY_MS - 1);
      expect(reInit).not.toHaveBeenCalled();

      vi.advanceTimersByTime(1);
      expect(reInit).toHaveBeenCalledTimes(1);
    });

    it("lets Embla immediately process an isolated slide-content resize", () => {
      const controller = createCarouselResizeController();
      const { api } = createApi();
      const slide = document.createElement("article");

      expect(controller.watchResize(api, [resizeEntry(slide)])).toBe(true);
    });

    it("folds slide observations into an active container resize", () => {
      const controller = createCarouselResizeController();
      const { api, container, reInit } = createApi();
      const slide = document.createElement("article");

      controller.watchResize(api, [resizeEntry(container, 900)]);
      controller.watchResize(api, [resizeEntry(container, 860)]);
      vi.advanceTimersByTime(20);
      expect(controller.watchResize(api, [resizeEntry(slide)])).toBe(false);
      vi.advanceTimersByTime(CAROUSEL_RESIZE_SETTLE_DELAY_MS);

      expect(reInit).toHaveBeenCalledTimes(1);
    });

    it("cancels a pending reInit during teardown", () => {
      const controller = createCarouselResizeController();
      const { api, container, reInit } = createApi();

      controller.watchResize(api, [resizeEntry(container, 900)]);
      controller.watchResize(api, [resizeEntry(container, 860)]);
      controller.cancel();
      vi.advanceTimersByTime(CAROUSEL_RESIZE_SETTLE_DELAY_MS);

      expect(reInit).not.toHaveBeenCalled();
    });

    it("does not reinitialize again for the unchanged observer delivery after reInit", () => {
      const controller = createCarouselResizeController();
      const { api, container, reInit } = createApi();
      reInit.mockImplementation(() => {
        expect(controller.watchResize(api, [resizeEntry(container, 860)])).toBe(true);
      });

      controller.watchResize(api, [resizeEntry(container, 900)]);
      controller.watchResize(api, [resizeEntry(container, 860)]);
      vi.advanceTimersByTime(CAROUSEL_RESIZE_SETTLE_DELAY_MS);
      vi.advanceTimersByTime(CAROUSEL_RESIZE_SETTLE_DELAY_MS * 3);

      expect(reInit).toHaveBeenCalledTimes(1);
    });

    it("accumulates subpixel width changes against the last accepted size", () => {
      const controller = createCarouselResizeController();
      const { api, container, reInit } = createApi();

      controller.watchResize(api, [resizeEntry(container, 900)]);
      controller.watchResize(api, [resizeEntry(container, 899.7)]);
      controller.watchResize(api, [resizeEntry(container, 899.4)]);
      vi.advanceTimersByTime(CAROUSEL_RESIZE_SETTLE_DELAY_MS);

      expect(reInit).toHaveBeenCalledTimes(1);
    });

    it("ignores an unchanged container delivery, but keeps Embla waiting while one is pending", () => {
      const controller = createCarouselResizeController();
      const { api, container, reInit } = createApi();

      controller.watchResize(api, [resizeEntry(container, 900)]);
      expect(controller.watchResize(api, [resizeEntry(container, 900)])).toBe(true);

      controller.watchResize(api, [resizeEntry(container, 860)]);
      expect(controller.watchResize(api, [resizeEntry(container, 860)])).toBe(false);
      vi.advanceTimersByTime(CAROUSEL_RESIZE_SETTLE_DELAY_MS);
      expect(reInit).toHaveBeenCalledTimes(1);
    });

    it("honors a custom settle delay", () => {
      const controller = createCarouselResizeController(10);
      const { api, container, reInit } = createApi();

      controller.watchResize(api, [resizeEntry(container, 900)]);
      controller.watchResize(api, [resizeEntry(container, 860)]);
      vi.advanceTimersByTime(9);
      expect(reInit).not.toHaveBeenCalled();
      vi.advanceTimersByTime(1);
      expect(reInit).toHaveBeenCalledTimes(1);
    });

    it("can be cancelled with nothing pending and used again", () => {
      const controller = createCarouselResizeController();
      const { api, container } = createApi();

      expect(() => controller.cancel()).not.toThrow();
      expect(controller.watchResize(api, [resizeEntry(container, 900)])).toBe(true);
    });

    // Each entry carries a contentRect that would report no change, so a
    // scheduled reInit proves which measurement was read.
    it.each([
      ["a border box list", { borderBoxSize: [{ inlineSize: 700 }], contentRect: { width: 900 } }],
      ["a single border box", { borderBoxSize: { inlineSize: 700 }, contentRect: { width: 900 } }],
      [
        "the content box when the border box is unusable",
        { borderBoxSize: [{ inlineSize: Number.NaN }], contentRect: { width: 700 } },
      ],
      [
        "the content box when the border box is empty",
        { borderBoxSize: [], contentRect: { width: 700 } },
      ],
    ])("measures the container from %s", (_name, sizes) => {
      const controller = createCarouselResizeController();
      const { api, container } = createApi();

      controller.watchResize(api, [resizeEntry(container, 900)]);
      const entry = { target: container, ...sizes } as unknown as ResizeObserverEntry;
      expect(controller.watchResize(api, [entry])).toBe(false);
    });

    it("measures the element itself when the entry has no usable size", () => {
      const controller = createCarouselResizeController();
      const { api, container } = createApi();
      const measure = vi
        .spyOn(container, "getBoundingClientRect")
        .mockReturnValue({ width: 640 } as DOMRect);

      controller.watchResize(api, [resizeEntry(container, 900)]);
      const bare = { target: container } as unknown as ResizeObserverEntry;
      expect(controller.watchResize(api, [bare])).toBe(false);
      const unusable = resizeEntry(container, Number.POSITIVE_INFINITY);
      expect(controller.watchResize(api, [unusable])).toBe(false);
      expect(measure).toHaveBeenCalledTimes(2);
    });
  });

  it("starts from the shared Embla options and applies overrides", () => {
    expect(getCarouselEmblaOptions()).toEqual({
      align: "start",
      containScroll: "trimSnaps",
      dragFree: true,
      slidesToScroll: "auto",
    });
    expect(getCarouselEmblaOptions({ dragFree: false, direction: "rtl" })).toEqual({
      align: "start",
      containScroll: "trimSnaps",
      dragFree: false,
      direction: "rtl",
      slidesToScroll: "auto",
    });
  });

  it("limits wheel gestures to the horizontal axis of the given element", () => {
    const element = document.createElement("div");
    expect(getCarouselWheelGestureOptions(element)).toEqual({
      forceWheelAxis: "x",
      target: element,
    });
    expect(getCarouselWheelGestureOptions(null).target).toBeUndefined();
    expect(getCarouselWheelGestureOptions().target).toBeUndefined();
  });

  describe("wheelGesturesForDirection", () => {
    function setup(direction: "ltr" | "rtl") {
      const embla = {
        internalEngine: () => ({ options: { direction } }),
        scrollProgress: () => 0.25,
        selectedScrollSnap: () => 3,
      } as unknown as EmblaCarouselType;
      const init = vi.fn();
      const plugin = { name: "wheelGestures", options: {}, init, destroy: vi.fn() };
      const wrapped = wheelGesturesForDirection(plugin as unknown as EmblaPluginType);
      const optionsHandler = {} as Parameters<EmblaPluginType["init"]>[1];
      wrapped.init(embla, optionsHandler);
      const received = init.mock.calls[0]![0] as EmblaCarouselType;
      return { embla, init, optionsHandler, received };
    }

    it("hands Embla through untouched left to right", () => {
      const { embla, init, optionsHandler, received } = setup("ltr");
      expect(received).toBe(embla);
      expect(init.mock.calls[0]![1]).toBe(optionsHandler);
    });

    it("reads the scroll progress from the other end right to left", () => {
      const { embla, init, optionsHandler, received } = setup("rtl");
      expect(received.scrollProgress()).toBe(0.75);
      expect(received.selectedScrollSnap()).toBe(3);
      expect(embla.scrollProgress()).toBe(0.25);
      expect(init.mock.calls[0]![1]).toBe(optionsHandler);
    });
  });
});
