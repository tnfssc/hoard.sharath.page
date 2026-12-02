import { describe, expect, it } from "vitest";

import { postAuthTarget } from "./navigation";

describe("postAuthTarget", () => {
  it.each([
    [undefined, "/app", false],
    ["/app/members", "/app/members", false],
    ["/invite/inv_1", "/invite/inv_1", false],
    ["/admin", "/admin", true],
    ["/admin/users", "/admin/users", true],
    ["/administrator", "/administrator", false],
    [
      "/_hoard/access/authorize?host=todo.acme.hoard.localhost&state=abc",
      "/_hoard/access/authorize?host=todo.acme.hoard.localhost&state=abc",
      true,
    ],
    ["https://evil.example/app", "/app", false],
    ["//evil.example", "/app", false],
    ["/\\evil.example", "/app", false],
  ])("%j → %s", (input, href, external) => {
    expect(postAuthTarget(input)).toEqual({ href, external });
  });
});
