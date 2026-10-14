import { describe, expect, it } from "vitest";
import { displayValue, isRenamable, otherAppNames, PENDING_TEXT, SECRET_TEXT } from "./wiring";

describe("wiring display (PC-169)", () => {
  it("never shows a secret and says when a value does not exist yet", () => {
    expect(displayValue({ name: "AWS_SECRET_ACCESS_KEY", value: "test", secret: true, source: "credentials" })).toBe(SECRET_TEXT);
    expect(displayValue({ name: "PREFLIGHT_QUEUE_JOBS_URL", value: "", pending: true, source: "jobs" })).toBe(PENDING_TEXT);
    expect(displayValue({ name: "AWS_ENDPOINT_URL", value: "http://floci:4566", source: "endpoint" })).toBe("http://floci:4566");
    // A secret that is also pending still shows no value.
    expect(displayValue({ name: "X", value: "s3cret", secret: true, pending: true, source: "n" })).toBe(SECRET_TEXT);
  });
  it("lets only the PREFLIGHT_ variables be renamed", () => {
    expect(isRenamable({ name: "PREFLIGHT_DB_X_HOST", value: "", source: "db" })).toBe(true);
    expect(isRenamable({ name: "AWS_ENDPOINT_URL", value: "", source: "endpoint" })).toBe(false);
  });
  it("lists the names chosen for the other variables only", () => {
    const vars = [{ name: "A", value: "", source: "n", alias: "APP_A" }, { name: "B", value: "", source: "n", alias: "APP_B" }, { name: "C", value: "", source: "n" }];
    expect(otherAppNames(vars, "A")).toEqual(["APP_B"]);
  });
});
