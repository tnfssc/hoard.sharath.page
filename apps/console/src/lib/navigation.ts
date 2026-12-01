import { safeReturnPath } from "@hoard/ui/lib/return-path";

/**
 * Where to go after sign-in. Same-origin paths only. /admin is a separate
 * system app and /_hoard/* is served by the server (e.g. the access gateway's
 * authorize step for app sign-in), so both need a full page load instead of a
 * router navigation.
 */
export function postAuthTarget(redirect: unknown): { href: string; external: boolean } {
  const href = safeReturnPath(redirect, "/app");
  const external =
    href === "/admin" || href.startsWith("/admin/") || href.startsWith("/admin?") || href.startsWith("/_hoard/");
  return { href, external };
}
