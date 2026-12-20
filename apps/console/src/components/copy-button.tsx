import { Check, Copy } from "lucide-react";
import { useEffect, useRef, useState, type ComponentProps } from "react";
import { toast } from "sonner";
import { cn } from "../lib/utils";
import { Button } from "./ui/button";

type CopyButtonProps = Omit<ComponentProps<typeof Button>, "onClick" | "children"> & {
  text: string | (() => string);
  label?: string;
};

export function CopyButton({
  text,
  label = "Copy",
  variant = "outline",
  size = "sm",
  className,
  ...props
}: CopyButtonProps) {
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  async function copy() {
    try {
      await navigator.clipboard.writeText(typeof text === "function" ? text() : text);
      setCopied(true);
      clearTimeout(timer.current);
      timer.current = setTimeout(() => setCopied(false), 1600);
    } catch {
      toast.error("Copy failed. Select and copy manually.");
    }
  }
  return (
    <Button
      type="button"
      variant={variant}
      size={size}
      className={cn(
        "relative overflow-hidden transition-[color,border-color,background-color,transform] duration-[var(--dur-fast)] ease-[var(--ease)]",
        copied && "border-success/50 bg-success/15 text-success-foreground hover:bg-success/20",
        className,
      )}
      {...props}
      onClick={() => void copy()}
    >
      <span className="relative inline-flex size-4 items-center justify-center" aria-hidden="true">
        <Copy
          className={cn(
            "absolute size-3.5 transition-[opacity,transform] duration-[var(--dur-fast)] ease-[var(--ease)]",
            copied ? "scale-50 opacity-0" : "scale-100 opacity-100",
          )}
        />
        <Check
          className={cn(
            "absolute size-3.5 transition-[opacity,transform] duration-[var(--dur-fast)] ease-[var(--ease)]",
            copied ? "scale-100 opacity-100" : "scale-50 opacity-0",
          )}
        />
      </span>
      <span aria-live="polite">{copied ? "Copied!" : label}</span>
    </Button>
  );
}
