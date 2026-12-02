---
name: research-cloudflare-nested-tls
description: Research 2026-12-02 — what it takes to serve two-level app hosts (<app>.<org>.<zone>) behind a Cloudflare Tunnel: Universal SSL, ACM cost and limits, Total TLS, DNS and cloudflared wildcard depth, per-org steps and API.
---

# Cloudflare: certificates for nested app hosts

**Status:** research, read in primary sources 2026-12-02 (R = read, U = unverified). Not run against a real
Cloudflare account. Used by `decision-nested-org-hostnames.md` and `docs/cloudflare-tunnel.md`.

| Question | Answer | Source |
| --- | --- | --- |
| Universal SSL depth | apex + one level only; `dev.www.example.com` uncovered (R) | [limitations](https://developers.cloudflare.com/ssl/edge-certificates/universal-ssl/limitations/) |
| Browser error when uncovered | `ERR_SSL_VERSION_OR_CIPHER_MISMATCH` / `SSL_ERROR_NO_CYPHER_OVERLAP` (R) | [version-cipher-mismatch](https://developers.cloudflare.com/ssl/troubleshooting/version-cipher-mismatch/) |
| ACM price | $10/month add-on, available on Free; per zone (U, implied) | [plans](https://www.cloudflare.com/plans/), [ACM](https://developers.cloudflare.com/ssl/edge-certificates/advanced-certificate-manager/) |
| ACM cert size | ≤ 50 hosts incl. the apex; each wildcard covers one level; several wildcards per cert OK (R) | ACM page |
| Edit a cert | no; order new → Active → delete old (R) | [rotation](https://developers.cloudflare.com/ssl/reference/certificate-rotation/) |
| Packs per zone | Enterprise up to 100; non-Enterprise undocumented (U), check `GET .../certificate_packs/quota` | ACM page |
| Order API | `POST /zones/{zone}/ssl/certificate_packs/order` `{type:"advanced", hosts, validation_method:"txt", validity_days:14/30/90/365, certificate_authority:"google"/"lets_encrypt"/"ssl_com"}`; token Zone → SSL and Certificates → Edit (R) | [API](https://developers.cloudflare.com/api/resources/ssl/subresources/certificate_packs/methods/create/) |
| Validation | automatic TXT on full-setup zones, usually minutes (R) | [DCV](https://developers.cloudflare.com/ssl/edge-certificates/changing-dcv-method/) |
| CA limits | LE via ACM: 90 days, 5 certs per identical host set per week; Google/SSL.com 14–90 days (R) | [CAs](https://developers.cloudflare.com/ssl/reference/certificate-authorities/) |
| Total TLS | per-hostname certs at any depth, needs ACM, **not for Tunnel hostnames** (R) | [Total TLS](https://developers.cloudflare.com/ssl/edge-certificates/additional-options/total-tls/) |
| DNS wildcard depth | `*.example.com` answers any depth unless a closer record exists; `*.acme` records allowed (R) | [wildcards](https://developers.cloudflare.com/dns/manage-dns-records/reference/wildcard-dns-records/) |
| cloudflared ingress wildcard | `*.example.com` matches any depth (suffix match in `matchHost`) (R) | [ingress.go](https://github.com/cloudflare/cloudflared/blob/master/ingress/ingress.go) |
| Tunnel docs on multi-level | "an advanced certificate may be required" (R) | [common errors](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/troubleshoot-tunnels/common-errors/) |
| Dashboard `*` route | accepted per community reports; add the DNS record yourself (U) | — |
| Cloudflare for SaaS | wildcard custom hostnames Enterprise-only; 100 free then $0.10/host (R) | [plans](https://developers.cloudflare.com/cloudflare-for-platforms/cloudflare-for-saas/plans/) |
| Subdomain zone / custom cert upload | Enterprise / Business+ only (R) | [subdomain setup](https://developers.cloudflare.com/dns/zone-setups/subdomain-setup/), [custom certs](https://developers.cloudflare.com/ssl/edge-certificates/custom-certificates/) |
| CF Access wildcard | one level only (R) | [app paths](https://developers.cloudflare.com/cloudflare-one/access-controls/policies/app-paths/) |

**Conclusion.** Nested behind a tunnel = ACM ($10/month per zone) + one cert order per org; DNS and ingress need
nothing per org (one `*` record, one `*.<zone>` rule). Flat one-level hosts on a zone apex are covered by the free
certificate. Per-org orders are automatable with one API call and a zone-scoped token.
