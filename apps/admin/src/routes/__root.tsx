import { ThemeProvider } from "@hoard/ui/components/theme-provider";
import { Button } from "@hoard/ui/components/ui/button";
import { Toaster } from "@hoard/ui/components/ui/sonner";
import { TooltipProvider } from "@hoard/ui/components/ui/tooltip";
import type { QueryClient } from "@tanstack/react-query";
import { useSuspenseQuery } from "@tanstack/react-query";
import { Outlet, createRootRouteWithContext } from "@tanstack/react-router";
import { ShieldAlert } from "lucide-react";
import { useEffect } from "react";

import { AdminHeader } from "@/components/admin-header";
import { followPrincipal, meQuery, signInHref } from "@/lib/hoard";

export interface RouterContext {
  queryClient: QueryClient;
}

export const Route = createRootRouteWithContext<RouterContext>()({
  // UX guard only: every admin API call is checked server-side.
  beforeLoad: async ({ context }) => {
    const me = await context.queryClient.ensureQueryData(meQuery);
    if (!me.user) {
      window.location.assign(signInHref());
      await new Promise(() => {}); // hold rendering while the browser leaves
    }
  },
  component: Root,
});

function Root() {
  return (
    <ThemeProvider>
      <TooltipProvider>
        <Gate />
        <Toaster />
      </TooltipProvider>
    </ThemeProvider>
  );
}

function Gate() {
  const { data: me } = useSuspenseQuery(meQuery);
  useEffect(() => followPrincipal(me), [me]);
  if (!me.user?.platformAdmin) return <NotAuthorized />;
  return (
    <div className="flex min-h-svh flex-col">
      <a
        href="#main-content"
        className="fixed top-3 left-3 z-50 -translate-y-24 rounded-md bg-background px-3 py-2 text-sm font-medium shadow-md outline-none transition-transform duration-[var(--dur-instant)] ease-[var(--ease)] focus-visible:translate-y-0 focus-visible:ring-[3px] focus-visible:ring-ring/50 motion-reduce:transition-none"
      >
        Skip to content
      </a>
      <AdminHeader />
      <main
        id="main-content"
        tabIndex={-1}
        className="mx-auto flex w-full max-w-6xl flex-1 flex-col gap-6 p-4 focus-visible:outline-none md:p-6 content-enter"
      >
        <Outlet />
      </main>
    </div>
  );
}

function NotAuthorized() {
  return (
    <div className="flex min-h-svh items-center justify-center p-6">
      <div className="flex flex-col items-center gap-3 text-center">
        <div className="flex size-10 items-center justify-center rounded-full bg-muted">
          <ShieldAlert className="size-5 text-muted-foreground" />
        </div>
        <div className="space-y-1">
          <h1 className="text-2xl font-semibold tracking-tight">Not authorized</h1>
          <p className="text-sm text-muted-foreground">Platform admin access is required to view this page.</p>
        </div>
        <Button asChild variant="outline" size="sm">
          <a href="/app">Back to console</a>
        </Button>
      </div>
    </div>
  );
}
