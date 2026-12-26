import { describe, expect, it } from "vitest";
import { APIError } from "./api";
import { plainDate, plainDates } from "./simulationLabels";
import { NotTested, acceptProblem, endOfDay } from "./warningAcceptance";

describe("accepting a warning", () => {
  it("asks for a test when the design was never tested as it is", () => {
    expect(acceptProblem(new NotTested()).kind).toBe("test_first");
    expect(acceptProblem(new APIError(404, "session_not_found", "x")).kind).toBe("test_first");
    expect(acceptProblem(new APIError(404, "version_not_found", "x")).kind).toBe("test_first");
  });

  it("names what the workload is missing instead of the server's schema message", () => {
    const problem = acceptProblem(new APIError(422, "invalid_workload", "Key: 'Workload.Name' Error:Field validation"));
    expect(problem).toEqual({ kind: "workload", field: "name", text: "To accept a warning, the project needs a name and a region first." });
  });

  it("does not ask for a name when it is a value that is wrong", () => {
    const problem = acceptProblem(new APIError(422, "invalid_workload", 'capacity "app_node_rps" must be a number greater than 0 (got -1)'));
    expect(problem).toMatchObject({ kind: "workload", field: "capacity", text: expect.stringContaining("A value in Traffic and limits can't be used") });
    expect(JSON.stringify(problem)).not.toContain("app_node_rps");
  });

  it("says why a design that is too small stands in the way", () => {
    const problem = acceptProblem(new APIError(422, "insufficient_model", "This design is too small to check. Add an entry point."));
    expect(problem).toEqual({ kind: "other", text: "A warning can be accepted once the design is more complete. This design is too small to check. Add an entry point." });
  });

  it("passes on the server's own reason, and says so when there was no answer", () => {
    expect(acceptProblem(new APIError(422, "cannot_accept_risk", "Only a warning can be accepted."))).toEqual({ kind: "other", text: "Only a warning can be accepted." });
    expect(acceptProblem(new TypeError("Failed to fetch"))).toMatchObject({ kind: "other", text: expect.stringContaining("did not answer") });
  });

  it("lets an end date count to the end of its day", () => {
    expect(endOfDay("2027-01-31")).toBe("2027-01-31T23:59:59Z");
    expect(endOfDay("")).toBeUndefined();
    expect(plainDate("2027-01-31T23:59:59Z")).toBe("31 Jan 2027");
    expect(plainDate("soon")).toBe("soon");
  });

  it("writes the server's dates the way the card does, and leaves names alone", () => {
    expect(plainDates("We found no way to logs-2024-01-01 (checked 2026-12-25).")).toBe("We found no way to logs-2024-01-01 (checked 25 Dec 2026).");
  });
});
