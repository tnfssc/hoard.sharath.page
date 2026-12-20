import { ThemeProvider } from "@/components/theme-provider";
import { Button } from "@/components/ui/button";
import { Toaster } from "@/components/ui/sonner";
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
      <Outlet />
      <Toaster />
    </ThemeProvider>
  );
}

function NotFound() {
  return (
    <main className="mx-auto max-w-3xl px-4 py-12">
      <div className="flex min-h-80 flex-col items-center justify-center gap-4 rounded-2xl border border-dashed p-8 text-center">
        <div className="space-y-1">
          <h1 className="text-lg font-medium tracking-tight">Page not found</h1>
          <p className="text-sm text-muted-foreground">Check the address or head back to the console.</p>
        </div>
        <div className="flex gap-2">
          <Button asChild>
            <Link to="/app">Console</Link>
          </Button>
          <Button asChild variant="outline">
            <Link to="/">Home</Link>
          </Button>
        </div>
      </div>
    </main>
  );
}
