import { describe, expect, it } from "vitest";

import { authSummary, baseUrlProblem, headerProblem, nameProblem, parseOAuthReturn, splitScopes } from "./connectors";

describe("connector form checks", () => {
  it("names follow the server's slug rule", () => {
    expect(nameProblem("linear-main")).toBeNull();
    expect(nameProblem("")).not.toBeNull();
    expect(nameProblem("Linear")).not.toBeNull();
    expect(nameProblem("1password")).not.toBeNull();
  });

  it("base URLs are absolute http(s) without query or credentials", () => {
    expect(baseUrlProblem("https://api.linear.app")).toBeNull();
    expect(baseUrlProblem("  https://api.example.com/v1 ")).toBeNull();
    expect(baseUrlProblem("api.example.com")).not.toBeNull();
    expect(baseUrlProblem("ftp://x.example")).not.toBeNull();
    expect(baseUrlProblem("https://u:p@api.example.com")).not.toBeNull();
    expect(baseUrlProblem("https://api.example.com/?a=1")).not.toBeNull();
  });

  it("header names exclude ones hoard drops", () => {
    expect(headerProblem("X-Api-Key")).toBeNull();
    expect(headerProblem("Authorization")).toBeNull();
    expect(headerProblem("X-Hoard-Foo")).not.toBeNull();
    expect(headerProblem("Cookie")).not.toBeNull();
    expect(headerProblem("bad header")).not.toBeNull();
  });

  it("summarizes how a credential is sent", () => {
    expect(authSummary({ kind: "secret" })).toBe("Bearer token");
    expect(authSummary({ kind: "secret", auth: { type: "header", header: "X-Api-Key" } })).toBe("X-Api-Key header");
    expect(authSummary({ kind: "secret", auth: { type: "basic", username: "ana" } })).toBe("Basic auth as ana");
    expect(authSummary({ kind: "oauth2", oauthClient: "github" })).toBe("OAuth via github");
    expect(authSummary({ kind: "composio" })).toBe("Composio API key");
  });

  it("splits scopes and reads the OAuth return query", () => {
    expect(splitScopes("repo, read:user\nrepo")).toEqual(["repo", "read:user"]);
    expect(parseOAuthReturn({ connection: "owner:gh", status: "connected" })).toEqual({
      connection: "owner:gh",
      status: "connected",
      error: undefined,
    });
    expect(parseOAuthReturn({ status: "weird" }).status).toBeUndefined();
  });
});
