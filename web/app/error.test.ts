// @vitest-environment jsdom
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import ErrorPage from "./error";

it("offers one retry action in the error page", () => {
  const container = document.createElement("div");
  const root = createRoot(container);
  const retry = vi.fn();
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  try {
    act(() => root.render(createElement(ErrorPage, { retry })));
    expect(container.querySelector("h1")?.textContent).toBe("Couldn’t load this page");
    expect(container.querySelectorAll("button, a")).toHaveLength(1);
    const button = container.querySelector("button");
    expect(button?.textContent).toBe("Try again");
    act(() => button?.click());
    expect(retry).toHaveBeenCalledOnce();
  } finally {
    act(() => root.unmount());
    vi.unstubAllGlobals();
  }
});
