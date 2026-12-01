import { ThemeProvider } from "@hoard/ui/components/theme-provider";
import { Button } from "@hoard/ui/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@hoard/ui/components/ui/empty";
import { Toaster } from "@hoard/ui/components/ui/sonner";
import { TooltipProvider } from "@hoard/ui/components/ui/tooltip";
import type { QueryClient } from "@tanstack/react-query";
import { Link, Outlet, createRootRouteWithContext } from "@tanstack/react-router";

export interface RouterContext {
  queryClient: QueryClient;
}

export const Route = createRootRouteWithContext<RouterContext>()({
  component: Root,
  notFoundComponent: NotFound,
});

function Root() {
  return (
    <ThemeProvider>
      <TooltipProvider>
        <Outlet />
        <Toaster />
      </TooltipProvider>
    </ThemeProvider>
  );
}

function NotFound() {
  return (
    <main className="mx-auto max-w-3xl px-4 py-12">
      <Empty className="min-h-80 border border-dashed">
        <EmptyHeader>
          <EmptyTitle>Page not found</EmptyTitle>
          <EmptyDescription>Check the address or head back to the console.</EmptyDescription>
        </EmptyHeader>
        <EmptyContent className="flex-row justify-center">
          <Button asChild>
            <Link to="/app">Console</Link>
          </Button>
          <Button asChild variant="outline">
            <Link to="/">Home</Link>
          </Button>
        </EmptyContent>
      </Empty>
    </main>
  );
}
