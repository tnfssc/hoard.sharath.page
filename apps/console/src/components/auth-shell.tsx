import { BrandMark } from "@hoard/ui/components/brand-mark";
import { ThemeToggle } from "@hoard/ui/components/theme-toggle";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@hoard/ui/components/ui/card";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";

/** Centered card layout for sign-in, sign-up and invitation pages. */
export function AuthShell({
  title,
  description,
  children,
  footer,
}: {
  title: string;
  description?: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
}) {
  return (
    <div className="dropzone-surface flex min-h-dvh flex-col bg-background">
      <header className="flex h-14 items-center justify-between px-4">
        <Link
          to="/"
          className="flex items-center gap-2 rounded-md font-semibold tracking-tight outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          <BrandMark className="size-6" />
          Hoard
        </Link>
        <ThemeToggle className="size-8" />
      </header>
      <main id="main-content" className="flex flex-1 items-start justify-center px-4 pt-[8vh] pb-12">
        <div className="w-full max-w-sm space-y-4 content-enter">
          <Card className="rounded-2xl border-border/90 shadow-2xl">
            <CardHeader>
              <CardTitle className="text-xl">{title}</CardTitle>
              {description ? <CardDescription>{description}</CardDescription> : null}
            </CardHeader>
            <CardContent>{children}</CardContent>
          </Card>
          {footer ? <div className="text-center text-sm text-muted-foreground">{footer}</div> : null}
        </div>
      </main>
    </div>
  );
}
