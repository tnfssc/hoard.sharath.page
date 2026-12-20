import { useQueryErrorResetBoundary } from "@tanstack/react-query";
import type { ErrorComponentProps } from "@tanstack/react-router";
import { useRouter } from "@tanstack/react-router";
import { TriangleAlert } from "lucide-react";
import { useEffect } from "react";

import { humanError } from "../lib/human-error";
import { Button } from "./ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "./ui/card";

/** Router-wide fallback. Shows API-written messages only, never raw error text. */
export function RouteError({ error }: ErrorComponentProps) {
  const router = useRouter();
  const queryErrorResetBoundary = useQueryErrorResetBoundary();

  useEffect(() => {
    // Suspense query errors must be reset before the router remounts the route.
    queryErrorResetBoundary.reset();
  }, [queryErrorResetBoundary]);

  return (
    <div className="mx-auto flex min-h-[60dvh] w-full max-w-2xl items-center px-4 py-12" data-router-error>
      <Card className="w-full">
        <CardHeader>
          <div className="mb-2 flex size-10 items-center justify-center rounded-md bg-destructive/10 text-destructive">
            <TriangleAlert aria-hidden="true" className="size-5" />
          </div>
          <CardTitle>This view could not be loaded</CardTitle>
          <CardDescription>{humanError(error, "Check your connection and retry.")}</CardDescription>
        </CardHeader>
        <CardContent>
          <Button type="button" onClick={() => void router.invalidate()}>
            Retry view
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}
