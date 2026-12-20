import { Check, Copy, Moon, Sun } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { toast } from "sonner";

import { cn, withViewTransition } from "./util";

export const BTN_PRIMARY =
  "inline-flex items-center justify-center gap-1.5 rounded-full bg-primary px-4 py-2 text-sm font-semibold text-primary-foreground shadow-xs hover:bg-primary/90 disabled:pointer-events-none disabled:opacity-50 outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50";

export const BTN_OUTLINE =
  "inline-flex items-center justify-center gap-1.5 rounded-full border border-border bg-card/85 px-3.5 py-1.5 text-xs font-medium text-foreground hover:bg-accent hover:text-accent-foreground disabled:pointer-events-none disabled:opacity-50 outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50";

export const BTN_GHOST =
  "inline-flex items-center justify-center gap-1.5 rounded-full px-2.5 py-1.5 text-xs font-medium text-muted-foreground hover:bg-accent hover:text-foreground disabled:pointer-events-none disabled:opacity-50 outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50";

export const BTN_DANGER =
  "inline-flex items-center justify-center gap-1.5 rounded-full bg-destructive px-3 py-1.5 text-xs font-semibold text-destructive-foreground hover:bg-destructive/90 disabled:pointer-events-none disabled:opacity-50 outline-none focus-visible:ring-[3px] focus-visible:ring-destructive/40";

export const INPUT_CLASS =
  "h-9 w-full rounded-xl border border-input bg-card/80 px-3 text-sm text-foreground placeholder:text-muted-foreground outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/40 disabled:opacity-50";

/** Hoard mark: heavy H with a golden folded-file corner on a graphite tile. */
export function BrandMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 64 64" aria-hidden="true" className={cn("size-6 shrink-0", className)}>
      <rect width="64" height="64" rx="14" fill="#12171b" />
      <path d="M12 12H24V26H40V12H44L52 20V52H40V38H24V52H12Z" fill="#f7f5ec" />
      <path d="M44 12V20H52Z" fill="#f6ce00" />
    </svg>
  );
}

export function CopyButton({
  text,
  label = "Copy",
  variant = "outline",
  className,
}: {
  text: string;
  label?: string;
  variant?: "outline" | "primary";
  className?: string;
}) {
  const [copied, setCopied] = useState(false);

  async function onCopy() {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      toast.error("Copy failed. Select the text manually.");
    }
  }

  return (
    <button
      type="button"
      onClick={onCopy}
      className={cn(
        variant === "primary" ? BTN_PRIMARY : BTN_OUTLINE,
        "h-8 px-3 text-xs",
        copied && "border-success/60 text-success-foreground",
        className,
      )}
    >
      {copied ? <Check className="size-3.5 text-success" /> : <Copy className="size-3.5" />}
      <span>{copied ? "Copied" : label}</span>
    </button>
  );
}

/** Inline two-step destructive confirmation that keeps action continuity right where the button lives. */
export function InlineConfirm({
  confirmLabel,
  confirmAriaLabel,
  disabled,
  onConfirm,
  children,
}: {
  confirmLabel: string;
  confirmAriaLabel?: string;
  disabled?: boolean;
  onConfirm: () => void;
  children: (arm: () => void) => ReactNode;
}) {
  const [armed, setArmed] = useState(false);

  useEffect(() => {
    if (!armed) return;
    const t = window.setTimeout(() => setArmed(false), 5000);
    return () => window.clearTimeout(t);
  }, [armed]);

  if (!armed) return <>{children(() => withViewTransition(() => setArmed(true)))}</>;

  return (
    <span className="inline-flex items-center gap-1">
      <button
        type="button"
        disabled={disabled}
        aria-label={confirmAriaLabel}
        className={cn(BTN_DANGER, "h-8 px-2.5")}
        onClick={() => {
          setArmed(false);
          onConfirm();
        }}
      >
        {confirmLabel}
      </button>
      <button
        type="button"
        disabled={disabled}
        className={cn(BTN_GHOST, "h-8 px-2")}
        onClick={() => withViewTransition(() => setArmed(false))}
      >
        Cancel
      </button>
    </span>
  );
}

export function ThemeToggle() {
  const [dark, setDark] = useState(() => document.documentElement.classList.contains("dark"));

  function toggle() {
    const next = !dark;
    setDark(next);
    document.documentElement.classList.toggle("dark", next);
    document.documentElement.style.colorScheme = next ? "dark" : "light";
    try {
      localStorage.setItem("hoard-theme", next ? "dark" : "light");
    } catch {
      // Storage blocked
    }
  }

  return (
    <button
      type="button"
      onClick={toggle}
      aria-label={dark ? "Switch to light mode" : "Switch to dark mode"}
      title={dark ? "Light mode" : "Dark mode"}
      className={cn(BTN_GHOST, "size-8 p-0")}
    >
      {dark ? <Sun className="size-4" /> : <Moon className="size-4" />}
    </button>
  );
}
