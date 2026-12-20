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
    <div className="dropzone-surface min-h-dvh bg-background">
      <header className="mx-auto flex h-16 max-w-5xl items-center justify-between px-4">
        <span className="flex items-center gap-2.5 font-semibold tracking-tight">
          <BrandMark className="size-7" />
          Hoard
        </span>
        <nav className="flex items-center gap-1.5" aria-label="Account">
          <ThemeToggle className="size-8" />
          {signedIn ? (
            <Button asChild size="sm" className="rounded-full px-4 font-semibold">
              <Link to="/app">{appsEnabled ? "Open console" : "Open files"}</Link>
            </Button>
          ) : (
            <>
              <Button asChild size="sm" variant="ghost" className="rounded-full">
                <Link to="/sign-in">Sign in</Link>
              </Button>
              <Button asChild size="sm" className="rounded-full px-4 font-semibold">
                <Link to="/sign-up">Get started</Link>
              </Button>
            </>
          )}
        </nav>
      </header>
      <main id="main-content" className="mx-auto max-w-5xl px-4 pt-16 pb-24 content-enter">
        <div className="max-w-2xl space-y-6">
          <span className="inline-flex items-center gap-2 rounded-full border border-primary/30 bg-primary/10 px-3 py-1 text-xs font-medium text-primary">
            {appsEnabled ? "Self-hosted little cloud" : "Self-hosted media & file vault"}
          </span>
          <h1 className="text-4xl font-semibold tracking-tight text-balance sm:text-5xl">
            {appsEnabled ? (
              "Your own little cloud for sites, apps and files."
            ) : (
              <>
                Drop a video, photo, or file. <span className="text-primary">Share the link.</span>
              </>
            )}
          </h1>
          <p className="text-lg text-muted-foreground text-pretty">
            {appsEnabled
              ? "Hoard is a self-hostable platform in one binary: host static sites and lightweight apps for your team, with orgs, roles, quotas and API keys built in."
              : "Upload from your browser or CLI, stream large videos with seeking, and share unguessable links with automatic expiry — all in one binary."}
          </p>
          <div className="flex flex-wrap gap-3 pt-1">
            <Button asChild size="lg" className="rounded-full px-6 font-semibold">
              <Link to={signedIn ? "/app" : "/sign-up"}>
                {signedIn ? (appsEnabled ? "Open console" : "Open files") : "Get started"}
              </Link>
            </Button>
            {!signedIn ? (
              <Button asChild size="lg" variant="outline" className="rounded-full px-6">
                <Link to="/sign-in">Sign in</Link>
              </Button>
            ) : null}
          </div>
        </div>
        <ul className="mt-16 grid gap-4 sm:grid-cols-2">
          {features.map((f) => (
            <li
              key={f.title}
              className="rounded-2xl border bg-card/80 p-5 transition-[border-color,transform] duration-[var(--dur-fast)] ease-[var(--ease)] hover:-translate-y-0.5 hover:border-primary/40"
            >
              <span className="mb-3 inline-flex size-9 items-center justify-center rounded-xl bg-primary/15 text-primary">
                <f.icon className="size-4" aria-hidden="true" />
              </span>
              <h2 className="font-medium">{f.title}</h2>
              <p className="mt-1 text-sm text-muted-foreground">{f.body}</p>
            </li>
          ))}
        </ul>
      </main>
    </div>
  );
}
