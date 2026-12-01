import { Button } from "@hoard/ui/components/ui/button";
import { Link } from "@tanstack/react-router";

/**
 * Route tabs of an app's pages. Each tab is its own URL (so a logs view can
 * be linked and survives reloads), hence links rather than in-page Tabs.
 */
export function AppTabs({ appId, current }: { appId: string; current: "overview" | "logs" }) {
  const tabs = [
    { id: "overview", label: "Overview", to: "/app/apps/$appId" },
    { id: "logs", label: "Logs", to: "/app/apps/$appId/logs" },
  ] as const;
  return (
    <nav aria-label="App sections" className="flex gap-1 border-b">
      {tabs.map((t) => {
        const active = t.id === current;
        return (
          <Button
            key={t.id}
            asChild
            variant="ghost"
            size="sm"
            className={
              active
                ? "-mb-px rounded-b-none border-b-2 border-primary text-foreground"
                : "-mb-px rounded-b-none border-b-2 border-transparent text-muted-foreground"
            }
          >
            <Link to={t.to} params={{ appId }} aria-current={active ? "page" : undefined}>
              {t.label}
            </Link>
          </Button>
        );
      })}
    </nav>
  );
}
