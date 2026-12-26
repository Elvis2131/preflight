import { describe, expect, it } from "vitest";
import { offeredValue, settingsOf, statedValue, stateValue } from "./statedSettings";

const engine = { key: "engine" }, type = { key: "load_balancer_type", sizing_field: "load_balancer_type" };
const values = [{ value: "application" }, { value: "network" }];

describe("what a design states about a service", () => {
  it("reads a setting, and says nothing when it is blank", () => {
    expect(statedValue({ serviceSettings: { engine: "oracle" } }, engine)).toBe("oracle");
    expect(statedValue({ serviceSettings: { engine: " " } }, engine)).toBe("");
    expect(statedValue({}, engine)).toBe("");
  });

  it("reads the sizing first, as the server does", () => {
    expect(statedValue({ sizing: { load_balancer_type: "network" }, serviceSettings: { load_balancer_type: "application" } }, type)).toBe("network");
    expect(statedValue({ serviceSettings: { load_balancer_type: "application" } }, type)).toBe("application");
  });

  it("matches an offered value whatever its capitals, and keeps one it does not know", () => {
    expect(offeredValue("Application", values)).toBe("application");
    expect(offeredValue("classic", values)).toBe("classic");
  });

  it("writes to one place, and keeps the other settings", () => {
    expect(stateValue({ sizing: { count: "2" }, serviceSettings: { load_balancer_type: "application", engine: "mysql" } }, type, "network"))
      .toEqual({ sizing: { count: "2", load_balancer_type: "network" }, serviceSettings: { engine: "mysql" } });
    expect(stateValue({ sizing: { count: "2" } }, engine, "mysql")).toEqual({ sizing: { count: "2" }, serviceSettings: { engine: "mysql" } });
  });

  it("takes a setting out when it is no longer stated", () => {
    expect(stateValue({ sizing: { load_balancer_type: "network" } }, type, "")).toEqual({ sizing: {}, serviceSettings: {} });
    expect(stateValue({ serviceSettings: { engine: "mysql" } }, engine, "").serviceSettings).toEqual({});
  });

  it("shows what is stated even when nobody offers a choice for it", () => {
    const offered = [{ key: "engine", label: "database engine", values: [{ value: "mysql", label: "MySQL" }] }];
    expect(settingsOf(offered, { serviceSettings: { engine: "mysql", storage_mode: "fast", blank: "" } }).map((o) => [o.key, o.label])).toEqual([["engine", "database engine"], ["storage_mode", "storage mode"]]);
    expect(settingsOf(undefined, {})).toEqual([]);
  });
});
