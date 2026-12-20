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
import { Link, useRouterState } from "@tanstack/react-router";
import { Fragment } from "react";

import { useActiveMembership } from "@/lib/live";

const LABELS: Record<string, string> = {
  app: "Files",
  members: "Members",
  "api-keys": "API keys",
  settings: "Settings",
  orgs: "Organizations",
  new: "New",
};

const NO_PAGE = new Set(["orgs"]);

export function AppHeader() {
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const segments = pathname.split("/").filter(Boolean);
  const orgName = useActiveMembership()?.name;
  const crumbs = segments.map((segment, index) => ({
    href: `/${segments.slice(0, index + 1).join("/")}`,
    isLast: index === segments.length - 1,
    label:
      index === 0 && segments.length > 1 && orgName
        ? orgName
        : (LABELS[segment] ?? segment.replace(/-/g, " ").replace(/\b\w/g, (c) => c.toUpperCase())),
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
