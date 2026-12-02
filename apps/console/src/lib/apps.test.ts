import { describe, expect, it } from "vitest";

import { appHost, newLabelProblem } from "./apps";

describe("appHost", () => {
  it("fills label and org into the server's template", () => {
    expect(appHost("http://{label}.{org}.hoard.localhost:3000/", "todo", "acme")).toBe(
      "todo.acme.hoard.localhost:3000",
    );
    expect(appHost("https://{label}.{org}.example.com/", "<random>", "acme")).toBe("<random>.acme.example.com");
  });
  it("is empty when app hosting is off", () => {
    expect(appHost("", "todo", "acme")).toBe("");
  });
});

describe("newLabelProblem", () => {
  it("allows empty (random) and names reserved only for org slugs", () => {
    expect(newLabelProblem("")).toBeNull();
    expect(newLabelProblem("admin")).toBeNull();
    expect(newLabelProblem("Bad Label")).not.toBeNull();
  });
});
