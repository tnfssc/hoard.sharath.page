import { describe, expect, it } from "vitest";

import cases from "../../../../../server/internal/slug/testdata/cases.json";
import { labelProblem, slugFromName, slugProblem } from "./slug";

describe("slug (shared cases with Go)", () => {
  it.each(cases.valid)("accepts %j", (s) => {
    expect(slugProblem(s)).toBeNull();
    expect(labelProblem(s)).toBeNull();
  });
  it.each(cases.invalid)("rejects %j", (s) => {
    expect(slugProblem(s)).not.toBeNull();
    if (!cases.labelOnly.includes(s)) expect(labelProblem(s)).not.toBeNull();
  });
  it.each(cases.labelOnly)("accepts %j as an app label only", (s) => {
    expect(labelProblem(s)).toBeNull();
    expect(slugProblem(s)).not.toBeNull();
  });
  it.each(cases.fromName)("derives $slug from $name", ({ name, slug }) => {
    expect(slugFromName(name)).toBe(slug);
  });
});
