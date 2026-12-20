import { Check, X } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";

/** Two-step inline confirm pill that auto-disarms after 4 seconds. */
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
    const id = window.setTimeout(() => setArmed(false), 4000);
    return () => window.clearTimeout(id);
  }, [armed]);

  if (!armed) return <>{children(() => setArmed(true))}</>;

  return (
    <div className="inline-flex items-center gap-1 rounded-full border border-destructive/50 bg-destructive/15 p-0.5 pl-2.5">
      <button
        type="button"
        disabled={disabled}
        onClick={() => {
          setArmed(false);
          onConfirm();
        }}
        aria-label={confirmAriaLabel ?? confirmLabel}
        className="inline-flex items-center gap-1 text-xs font-medium text-destructive hover:underline"
      >
        <Check className="size-3" />
        {confirmLabel}
      </button>
      <button
        type="button"
        onClick={() => setArmed(false)}
        aria-label="Cancel"
        className="inline-flex size-6 items-center justify-center rounded-full text-muted-foreground hover:bg-muted hover:text-foreground"
      >
        <X className="size-3" />
      </button>
    </div>
  );
}
