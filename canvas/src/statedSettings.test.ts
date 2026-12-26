import { describe, expect, it } from "vitest";
import { offeredValue, settingsOf, statedValue, statedValues, stateValue } from "./statedSettings";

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

  it("reads what an earlier version kept among the capabilities of a VPC, and moves it when it is changed", () => {
    const dns = { key: "enable_dns_hostnames", capability_field: "enable_dns_hostnames" }, old = { capability: { enable_dns_hostnames: "true", design_account_role: "prod" } };
    expect(statedValue(old, dns)).toBe("true");
    expect(statedValue({ capability: { engine: "mysql" } }, engine)).toBe(""); // the server does not read this one there
    expect(stateValue(old, dns, "false")).toEqual({ serviceSettings: { enable_dns_hostnames: "false" }, capability: { design_account_role: "prod" } });
    expect(stateValue(old, dns, "").capability).toEqual({ design_account_role: "prod" });
  });

  it("keeps a setting among the capabilities when the server reads it there and nowhere else", () => {
    const standby = { key: "multi_az", capability_field: "multi_az", in_capability: true }, old = { capability: { design_account_role: "prod" }, serviceSettings: { engine: "mysql" } };
    const on = stateValue(old, standby, "true");
    expect(on).toEqual({ capability: { design_account_role: "prod", multi_az: "true" }, serviceSettings: { engine: "mysql" } });
    expect(statedValue(on, standby)).toBe("true");
    expect(stateValue(on, standby, "")).toEqual({ capability: { design_account_role: "prod" }, serviceSettings: { engine: "mysql" } });
    expect(stateValue({}, standby, "false").capability).toEqual({ multi_az: "false" });
  });

  it("finds a second place that states something else, and is quiet when both say the same", () => {
    const dns = { key: "enable_dns_hostnames", capability_field: "enable_dns_hostnames" };
    expect(statedValues({ serviceSettings: { enable_dns_hostnames: "true" }, capability: { enable_dns_hostnames: "false" } }, dns)).toEqual(["true", "false"]);
    expect(statedValues({ serviceSettings: { enable_dns_hostnames: "true" }, capability: { enable_dns_hostnames: "TRUE" } }, dns)).toEqual(["true"]);
    expect(statedValues({ serviceSettings: { engine: "mysql" } }, engine)).toEqual(["mysql"]);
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

  // Designs drawn before service settings existed state a network's name settings among its capabilities.
  it("reads what an older design states among its capabilities, and moves it when it is changed", () => {
    const dns = { key: "enable_dns_support", capability_field: "enable_dns_support" };
    const old = { capability: { enable_dns_support: "true", design_account_role: "prod" } };
    expect(statedValue(old, dns)).toBe("true");
    expect(statedValue(old, { key: "enable_dns_support" })).toBe(""); // only where the server says it counts
    expect(stateValue(old, dns, "false")).toEqual({ sizing: undefined, serviceSettings: { enable_dns_support: "false" }, capability: { design_account_role: "prod" } });
    expect(stateValue(old, dns, "").capability).toEqual({ design_account_role: "prod" });
    expect(stateValue({}, dns, "true")).toEqual({ sizing: undefined, serviceSettings: { enable_dns_support: "true" } });
  });

  it("gives both answers of a design that says two things, and one when it says the same twice", () => {
    const dns = { key: "enable_dns_support", capability_field: "enable_dns_support" };
    expect(statedValues({ capability: { enable_dns_support: "true" }, serviceSettings: { enable_dns_support: "false" } }, dns)).toEqual(["false", "true"]);
    expect(statedValues({ capability: { enable_dns_support: "True" }, serviceSettings: { enable_dns_support: "true " } }, dns)).toEqual(["true"]);
    expect(statedValues({ sizing: { load_balancer_type: "network" }, serviceSettings: { load_balancer_type: "application" } }, type)).toEqual(["network", "application"]);
    expect(statedValues({}, dns)).toEqual([]);
  });

  it("shows what is stated even when nobody offers a choice for it", () => {
    const offered = [{ key: "engine", label: "database engine", values: [{ value: "mysql", label: "MySQL" }] }];
    expect(settingsOf(offered, { serviceSettings: { engine: "mysql", storage_mode: "fast", blank: "" } }).map((o) => [o.key, o.label])).toEqual([["engine", "database engine"], ["storage_mode", "storage mode"]]);
    expect(settingsOf(undefined, {})).toEqual([]);
  });
});
