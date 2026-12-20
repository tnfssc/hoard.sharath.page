import { createFileRoute } from "@tanstack/react-router";

import { FilesWorkspace } from "@/components/files/files-workspace";

export const Route = createFileRoute("/app/files")({
  component: FilesWorkspace,
});
