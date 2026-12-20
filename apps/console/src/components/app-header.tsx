import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "@hoard/ui/components/ui/breadcrumb";
import { Separator } from "@hoard/ui/components/ui/separator";
import { SidebarTrigger } from "@hoard/ui/components/ui/sidebar";
import { useLiveQuery } from "@tanstack/react-db";
import { useQuery } from "@tanstack/react-query";
import { Link, useRouterState } from "@tanstack/react-router";
import { Fragment, useMemo } from "react";

import { configQuery } from "@/lib/hoard";
import { useActiveMembership, useLive } from "@/lib/live";

const LABELS: Record<string, string> = {
  app: "Overview",
  files: "Files",
  apps: "Apps",
  members: "Members",
  "api-keys": "API keys",
  connectors: "Connectors",
  settings: "Settings",
  account: "Account",
  orgs: "Organizations",
  new: "New",
};

// Path segments with no page of their own render as plain text.
const NO_PAGE = new Set(["orgs"]);

function labelFor(segment: string) {
  return LABELS[segment] ?? segment.replace(/-/g, " ").replace(/\b\w/g, (c) => c.toUpperCase());
}

export function AppHeader() {
  const appsEnabled = useQuery(configQuery).data?.appsEnabled ?? false;
  return appsEnabled ? <AppHeaderWithApps /> : <AppHeaderBar appsEnabled={false} appLabels={EMPTY_MAP} />;
}

const EMPTY_MAP = new Map<string, string>();

function AppHeaderWithApps() {
  const { apps } = useLive();
  const appList = useLiveQuery((q) => q.from({ a: apps }));
  const appLabels = useMemo(() => new Map((appList.data ?? []).map((a) => [a.id, a.label])), [appList.data]);
  return <AppHeaderBar appsEnabled appLabels={appLabels} />;
}

function AppHeaderBar({ appsEnabled, appLabels }: { appsEnabled: boolean; appLabels: Map<string, string> }) {
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const segments = pathname.split("/").filter(Boolean);
  // Deeper pages hang off the org ("Acme / Settings"); /app reads "Files" when apps are parked.
  const orgName = useActiveMembership()?.name;
  const crumbs = segments.map((segment, index) => ({
    href: `/${segments.slice(0, index + 1).join("/")}`,
    isLast: index === segments.length - 1,
    label:
      index === 0 && segments.length > 1 && orgName
        ? orgName
        : index === 0 && segment === "app" && !appsEnabled
          ? "Files"
          : (appLabels.get(segment) ?? (segment.startsWith("app_") ? "App" : labelFor(segment))),
    linkable: !NO_PAGE.has(segment),
  }));

  return (
    <header className="flex h-14 shrink-0 items-center gap-2 border-b px-4">
      <SidebarTrigger className="-ml-1" />
      <Separator orientation="vertical" className="mr-2 h-4!" />
      <Breadcrumb className="min-w-0 flex-1 overflow-hidden">
        <BreadcrumbList className="flex-nowrap overflow-hidden">
          {crumbs.map((crumb, i) => (
            <Fragment key={crumb.href}>
              {i > 0 ? <BreadcrumbSeparator className="hidden shrink-0 sm:block" /> : null}
              <BreadcrumbItem className={crumb.isLast ? "min-w-0" : "hidden shrink-0 sm:inline-flex"}>
                {crumb.isLast ? (
                  <BreadcrumbPage className="block truncate whitespace-nowrap">{crumb.label}</BreadcrumbPage>
                ) : !crumb.linkable ? (
                  <span className="whitespace-nowrap">{crumb.label}</span>
                ) : (
                  <BreadcrumbLink asChild>
                    <Link to={crumb.href} className="whitespace-nowrap">
                      {crumb.label}
                    </Link>
                  </BreadcrumbLink>
                )}
              </BreadcrumbItem>
            </Fragment>
          ))}
        </BreadcrumbList>
      </Breadcrumb>
    </header>
  );
}
