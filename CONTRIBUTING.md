# Contributing

Thanks for considering a contribution.

Hoard is a self-hostable platform that ships as a single binary. Changes should preserve that shape: no required
sidecar services, no required external accounts.

## Development

```sh
mise install && pnpm install
pnpm typecheck && pnpm lint && pnpm test && pnpm build
docker build -t hoard:test .
```

## Guidelines

- Keep runtime dependencies minimal. Go standard library first.
- The panels use only the public core API; don't add private endpoints for them.
- Tenant always comes from the session or API key, never from the URL.
- Add or update tests for behavior changes (Go tests run on both database drivers).
- Do not commit generated data, `.env`, or secrets.

## Pull Requests

Before opening a PR, run the checks above and include a short explanation of the behavior change, risk, and
verification performed.
