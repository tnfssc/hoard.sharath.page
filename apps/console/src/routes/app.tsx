import { useSuspenseQuery } from "@tanstack/react-query";
import { Navigate, Outlet, createFileRoute, redirect, useRouterState } from "@tanstack/react-router";

import { AppHeader } from "@/components/app-header";
import { meQuery } from "@/lib/hoard";

export const Route = createFileRoute("/app")({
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

  if (!me.activeOrg && pathname !== "/app/orgs/new") {
    return <Navigate to="/app/orgs/new" />;
  }

  return (
    <div className="flex min-h-svh flex-col">
      <a
        href="#main-content"
        className="sr-only fixed top-4 left-4 z-50 rounded-md bg-background px-3 py-2 text-sm font-medium shadow-md focus:not-sr-only focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        Skip to main content
      </a>
      <AppHeader me={me} />
      <main
        id="main-content"
        tabIndex={-1}
        className="mx-auto flex w-full max-w-6xl min-w-0 flex-1 flex-col gap-6 p-4 focus-visible:outline-none md:p-6 content-enter"
      >
        <Outlet />
      </main>
    </div>
  );
}
