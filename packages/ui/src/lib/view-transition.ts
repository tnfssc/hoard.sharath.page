import { flushSync } from "react-dom";

type StartVT = (cb: () => void) => { finished: Promise<void> };

/** Runs a DOM state update inside `document.startViewTransition` when supported and motion is allowed. */
export function runViewTransition(update: () => void): void {
  if (
    typeof document === "undefined" ||
    (typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches)
  ) {
    update();
    return;
  }
  const start = (document as Document & { startViewTransition?: StartVT }).startViewTransition;
  if (typeof start !== "function") {
    update();
    return;
  }
  try {
    start.call(document, () => flushSync(update)).finished.catch(() => {});
  } catch {
    update();
  }
}
