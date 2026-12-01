# Access: who can open an app

Every app has an access policy. hoard enforces it in front of the app's static files and functions, like
Cloudflare Access: visitors sign in on the control plane once, and each app host gets its own session.

## Policies

Set by org admins with `PUT /_hoard/api/v1/apps/{id}/access`. New apps start with the org's default policy
(`PUT /_hoard/api/v1/org/access-policy`, default `public`).

```jsonc
{ "mode": "public" }                                   // anyone, no sign-in
{ "mode": "org" }                                      // members of the app's org
{ "mode": "allowlist", "emails": ["ana@example.com", "@partner.io"], "orgMembers": true }
```

- `allowlist` entries are exact emails or `@domain` (that domain only, not its subdomains). Up to 500 entries.
  `orgMembers: true` lets org members in too. Invalid policies get `400 invalid_policy`.
- Policy edits, member removal, bans and sign-out take effect on the visitor's next request.

## Identity in functions

On protected apps (`org`, `allowlist`) every request that reaches a function carries:

| Header                                  | Value                                                    |
| --------------------------------------- | -------------------------------------------------------- |
| `Hoard-Access-Authenticated-User-Email` | Signed-in user's email (lowercase)                       |
| `Hoard-Access-Authenticated-User-Id`    | User id (`usr_…`)                                        |
| `Hoard-Access-Jwt-Assertion`            | EdDSA (Ed25519) JWT, valid 5 minutes, minted per request |

hoard removes any client-sent `Hoard-Access-*` and `X-Hoard-*` headers before setting these, and strips its own
cookies, so functions can trust the headers as-is. Public apps get none of them (no sign-in happens).

```js
export default async function (req) {
  const email = req.headers.get("hoard-access-authenticated-user-email"); // null on public apps
  if (!email) return new Response("sign-in required", { status: 401 });
  return Response.json({ hello: email });
}
```

JWT claims: `iss` (control-plane URL), `aud` and `app` (app id), `sub` (user id), `email`, `org` (the app's org
id), `role` (`admin`/`member` in that org; absent for outsiders on an allowlist), `host`, `iat`, `exp`. Verify
it (when forwarding to another service) with the JWKS at `https://<control host>/_hoard/access/certs` or
`https://<app host>/.hoard/certs`.

## Sign-out

- Link to `/.hoard/logout` on the app host to end the app's session; it then offers signing out of hoard.
- Signing out of hoard (console, or that page) ends every app session of the user.
- A `fetch()` from the page after the session ends gets `401 {"error":{"code":"access_required"}}`; reload the
  page to sign in again. Only top-level page loads are redirected to sign-in.

## Reserved

- Paths under `/.hoard/` on app hosts never reach the app.
- Cookies named `hoard_session`, `hoard_app`, `hoard_state_*` (with or without `__Host-`) are hoard's: they are
  removed from requests to the app, and `Set-Cookie` for them from functions is dropped.

## How it works (operators)

1. Protected app host, no valid app session: the gateway sets a host-only state cookie and redirects to
   `<BASE_URL>/_hoard/access/authorize?host=<app host>&state=…`.
2. The control host needs the console session (else `/sign-in?redirect=<authorize URL>`), evaluates the
   policy (deny page with "sign in as someone else" when it fails) and redirects to
   `<app URL>/.hoard/callback?code=…&state=…` with a single-use, 60-second code bound to that app and state.
3. The callback requires the matching state cookie, redeems the code in-process and sets the app session cookie
   (`__Host-hoard_app` over https, `hoard_app` on plain-http dev hosts; host-only, HttpOnly, SameSite=Lax,
   24 h, stored server-side and revocable), then returns to the original path.

Settings: `HOARD_SECRET` (≥32 chars; else generated into `DATA_DIR/hoard.secret`, 0600) derives the state-cookie
key and the JWT signing key. Behind Cloudflare Tunnel or another proxy, set `TRUSTED_PROXIES` to the proxy's
IPs/CIDRs so `X-Forwarded-Proto` (and `CF-Connecting-IP`) are believed; otherwise the scheme comes from
`BASE_URL`.
