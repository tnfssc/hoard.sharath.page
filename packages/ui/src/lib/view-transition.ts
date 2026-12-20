import { flushSync } from "react-dom";

type StartVT = (
  callbackOrOptions: (() => void | Promise<void>) | { update: () => void | Promise<void>; types?: string[] },
) => {
  finished: Promise<void>;
  ready: Promise<void>;
  updateCallbackDone: Promise<void>;
};

function prefersReducedMotion(): boolean {
  return typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

/**
 * Runs a DOM state update inside the browser's View Transitions API when
 * supported and motion is allowed. Falls back cleanly to a synchronous update.
 */
export function runViewTransition(update: () => void, types?: string[]): void {
  if (typeof document === "undefined" || prefersReducedMotion()) {
    update();
    return;
  }
  const start = (document as Document & { startViewTransition?: StartVT }).startViewTransition;
  if (typeof start !== "function") {
    update();
    return;
  }
  const run = () => {
    flushSync(() => {
      update();
    });
  };
  try {
    if (types && types.length > 0) {
      start.call(document, { update: run, types });
    } else {
      start.call(document, run);
    }
  } catch {
    update();
  }
}
