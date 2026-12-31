// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { LoadingMark } from "@/components/LoadingMark";

const branding = vi.hoisted(() => ({ markUrl: null as string | null }));
vi.mock("@/hooks/useBranding", () => ({ useBranding: () => branding }));
vi.mock("@/components/PrairieBrand", () => ({ PrairieBrand: () => <img alt="" /> }));

afterEach(() => {
  cleanup();
  branding.markUrl = null;
});

describe("LoadingMark", () => {
  it("announces what is loading over the animated mark", () => {
    render(<LoadingMark size="screen" label="Loading libraries" />);
    const status = screen.getByRole("status");
    expect(status.textContent).toBe("Loading libraries");
    expect(status.getAttribute("data-size")).toBe("screen");
    expect(status.querySelectorAll("path")).toHaveLength(2);
  });

  it("shows the server's own mark when it has one", () => {
    branding.markUrl = "/custom-mark.png";
    render(<LoadingMark />);
    const status = screen.getByRole("status");
    expect(status.querySelector("img")).not.toBeNull();
    expect(status.querySelector("path")).toBeNull();
  });
});
