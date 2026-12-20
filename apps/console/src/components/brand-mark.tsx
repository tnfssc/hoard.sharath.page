import { cn } from "../lib/utils";

/**
 * Hoard mark (legacy/go/public/logo.svg): a heavy H, two storage uprights
 * joined by a shelf, with a folded-file corner as the only accent.
 */
export function BrandMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 64 64" aria-hidden="true" className={cn("size-6 shrink-0", className)}>
      <rect width="64" height="64" rx="14" fill="#12171b" />
      <path d="M12 12H24V26H40V12H44L52 20V52H40V38H24V52H12Z" fill="#f7f5ec" />
      <path d="M44 12V20H52Z" fill="#f6ce00" />
    </svg>
  );
}
