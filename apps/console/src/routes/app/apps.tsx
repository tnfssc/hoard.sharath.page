import { Button } from "@hoard/ui/components/ui/button";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@hoard/ui/components/ui/empty";
import { createFileRoute } from "@tanstack/react-router";
import { Boxes } from "lucide-react";

import { PageHeader } from "@/components/page-header";

export const Route = createFileRoute("/app/apps")({
  component: Apps,
});

// Seam: app bundles, deploys and hostnames are being designed separately.
// This page will list the org's apps from the core API once they exist.
function Apps() {
  return (
    <>
      <PageHeader title="Apps" description="Sites and apps deployed by this organization." />
      <Empty className="min-h-80 border border-dashed">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <Boxes />
          </EmptyMedia>
          <EmptyTitle>No apps yet</EmptyTitle>
          <EmptyDescription>
            Deploying sites and apps is coming soon. You'll upload a directory of static files plus optional functions,
            or let an agent deploy with an API key.
          </EmptyDescription>
        </EmptyHeader>
        <EmptyContent>
          <Button disabled>Deploy an app</Button>
        </EmptyContent>
      </Empty>
    </>
  );
}
