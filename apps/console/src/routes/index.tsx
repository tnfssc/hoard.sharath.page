import { BrandMark } from "@hoard/ui/components/brand-mark";
import { ThemeToggle } from "@hoard/ui/components/theme-toggle";
import { Button } from "@hoard/ui/components/ui/button";
import { useQuery } from "@tanstack/react-query";
import { Link, createFileRoute } from "@tanstack/react-router";
import { Boxes, Clock, Film, Globe, KeyRound, ShieldCheck, Upload } from "lucide-react";

import { configQuery, meQuery } from "@/lib/hoard";

export const Route = createFileRoute("/")({
  component: Landing,
});

const FILE_FEATURES = [
  {
    icon: Upload,
    title: "Drop and share",
    body: "Drag, pick, or paste videos, photos, and files from your browser and copy a short link.",
  },
  {
    icon: Film,
    title: "Built for large videos",
    body: "Automatic chunked uploads and HTTP Range seeking so recordings play right in the browser.",
  },
  {
    icon: Clock,
    title: "Expiring or permanent",
    body: "Configure a default lifetime per org, override per upload, or keep files forever.",
  },
  {
    icon: KeyRound,
    title: "CLI and agents ready",
    body: "API keys and `hoard upload` let scripts and coding agents drop files into the same space.",
  },
];

const PLATFORM_FEATURES = [
  {
    icon: Boxes,
    title: "Sites and apps",
    body: "Static files plus small server functions, deployed from one directory.",
  },
  { icon: Globe, title: "Your domains", body: "Every org gets its own subdomain; every app gets a hostname." },
  {
    icon: ShieldCheck,
    title: "Access control",
    body: "Org members, roles and per-app allowlists, like an access gateway.",
  },
  {
    icon: KeyRound,
    title: "Built for agents",
    body: "API keys so coding agents can deploy and update on your behalf.",
  },
];

function Landing() {
  const me = useQuery(meQuery);
  const appsEnabled = useQuery(configQuery).data?.appsEnabled ?? false;
  const signedIn = Boolean(me.data?.user);
  const features = appsEnabled ? PLATFORM_FEATURES : FILE_FEATURES;

  return (
    <div className="min-h-dvh">
      <header className="mx-auto flex h-14 max-w-5xl items-center justify-between px-4">
        <span className="flex items-center gap-2 font-semibold tracking-tight">
          <BrandMark className="size-6" />
          Hoard
        </span>
        <nav className="flex items-center gap-1" aria-label="Account">
          <ThemeToggle className="size-8" />
          {signedIn ? (
            <Button asChild size="sm">
              <Link to="/app">{appsEnabled ? "Open console" : "Open files"}</Link>
            </Button>
          ) : (
            <>
              <Button asChild size="sm" variant="ghost">
                <Link to="/sign-in">Sign in</Link>
              </Button>
              <Button asChild size="sm">
                <Link to="/sign-up">Get started</Link>
              </Button>
            </>
          )}
        </nav>
      </header>
      <main id="main-content" className="mx-auto max-w-5xl px-4 pt-20 pb-24 content-enter">
        <div className="max-w-2xl space-y-6">
          <h1 className="text-4xl font-semibold tracking-tight text-balance sm:text-5xl">
            {appsEnabled
              ? "Your own little cloud for sites, apps and files."
              : "Drop a video, photo, or file. Share the link."}
          </h1>
          <p className="text-lg text-muted-foreground text-pretty">
            {appsEnabled
              ? "Hoard is a self-hostable platform in one binary: host static sites and lightweight apps for your team, with orgs, roles, quotas and API keys built in."
              : "Hoard is a self-hosted file and media host in one binary: upload from your browser or CLI, stream large videos, and share unguessable links with automatic expiry."}
          </p>
          <div className="flex flex-wrap gap-2">
            <Button asChild size="lg">
              <Link to={signedIn ? "/app" : "/sign-in"}>
                {signedIn ? (appsEnabled ? "Open console" : "Open files") : "Sign in"}
              </Link>
            </Button>
          </div>
        </div>
        <ul className="mt-16 grid gap-6 sm:grid-cols-2">
          {features.map((f) => (
            <li key={f.title} className="rounded-xl border p-5">
              <f.icon className="mb-3 size-5 text-muted-foreground" aria-hidden="true" />
              <h2 className="font-medium">{f.title}</h2>
              <p className="mt-1 text-sm text-muted-foreground">{f.body}</p>
            </li>
          ))}
        </ul>
      </main>
    </div>
  );
}
