import { SidebarInset, SidebarProvider } from "@hoard/ui/components/ui/sidebar";
import { useSuspenseQuery } from "@tanstack/react-query";
import { Navigate, Outlet, createFileRoute, redirect, useRouterState } from "@tanstack/react-router";
import { useEffect } from "react";

import { AppHeader } from "@/components/app-header";
import { AppSidebar } from "@/components/app-sidebar";
import { followPrincipal, meQuery } from "@/lib/hoard";

export const Route = createFileRoute("/app")({
  // The server is the real guard (every API call checks the session); this
  // only avoids rendering the shell for signed-out visitors.
  beforeLoad: async ({ context, location }) => {
    const me = await context.queryClient.ensureQueryData(meQuery);
    if (!me.user) {
      throw redirect({ to: "/sign-in", search: { redirect: location.href } });
    }
  },
  component: AppLayout,
});

function AppLayout() {
  const { data: me } = useSuspenseQuery(meQuery);
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  // A refetched me (focus, a feed restart) can show another org or user:
  // live collections follow it.
  useEffect(() => followPrincipal(me), [me]);

  // Every tenant screen needs an active org; send org-less users to create one.
  if (!me.activeOrg && pathname !== "/app/orgs/new") {
    return <Navigate to="/app/orgs/new" />;
  }

  return (
    <SidebarProvider>
      <a
        href="#main-content"
        className="sr-only fixed top-4 left-4 z-50 rounded-md bg-background px-3 py-2 text-sm font-medium shadow-md focus:not-sr-only focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        Skip to main content
      </a>
      <AppSidebar me={me} />
      <SidebarInset className="min-w-0">
        <AppHeader />
        <div
          id="main-content"
          tabIndex={-1}
          className="flex w-full min-w-0 flex-1 flex-col gap-6 p-4 focus-visible:outline-none md:p-6 content-enter"
        >
          <Outlet />
        </div>
      </SidebarInset>
    </SidebarProvider>
  );
}
