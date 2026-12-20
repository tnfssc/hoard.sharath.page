import "./styles.css";

import { RouteError } from "@hoard/ui/components/route-error";
import { QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createRouter } from "@tanstack/react-router";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import { queryClient } from "./lib/hoard";
import { routeTree } from "./routeTree.gen";

const router = createRouter({
  routeTree,
  // Mounted at /admin by the Go server (see server/internal/sysapps).
  basepath: "/admin",
  context: { queryClient },
  defaultPreload: "intent",
  defaultPreloadStaleTime: 0,
  defaultPendingMs: 100,
  defaultPendingMinMs: 300,
  defaultErrorComponent: RouteError,
  defaultViewTransition: true,
  scrollRestoration: true,
});

router.subscribe("onResolved", () => {
  document.documentElement.dataset.navigation = "client";
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}

const root = document.getElementById("root");
if (!root) throw new Error("#root missing from index.html");
createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
