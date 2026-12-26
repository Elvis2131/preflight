import type { ServiceSettingOption } from "./api";
import type { CanvasNodeData } from "./types";

// A setting is a fact about a service that changes what it can connect to. The server's catalogue says which ones a
// service has. These read and write what the design states for one, and leave everything else alone.

export const NOT_STATED = "Not stated";

export type StatedSettings = Pick<CanvasNodeData, "sizing" | "serviceSettings"> & Partial<Pick<CanvasNodeData, "capability">>;
type Option = Pick<ServiceSettingOption, "key" | "sizing_field" | "capability_field" | "in_capability">;

// statedValues is every different answer the design gives, the first one from the place that counts most. A design from
// before service settings existed can state one among its capabilities.
export function statedValues({ sizing, serviceSettings, capability }: StatedSettings, { key, sizing_field, capability_field }: Option): string[] {
  const places = [sizing_field && sizing?.[sizing_field], serviceSettings?.[key], capability_field && capability?.[capability_field]];
  const said = places.map((value) => value?.trim() ?? "").filter(Boolean);
  return said.filter((value, i) => said.findIndex((other) => other.toLowerCase() === value.toLowerCase()) === i);
}

// statedValue is what the design says, or "". A value given in the sizing wins, as it does on the server.
export function statedValue(node: StatedSettings, option: Option): string {
  return statedValues(node, option)[0] ?? "";
}

// offeredValue is the offered value that means the stated one, or the stated one itself: a design can hold a value
// this list does not have, and it must stay visible.
export function offeredValue(stated: string, values: { value: string }[]): string {
  return values.find((v) => v.value.toLowerCase() === stated.toLowerCase())?.value ?? stated;
}

// stateValue writes one setting, in the place it belongs, and removes every other copy. "" takes it out.
export function stateValue({ sizing, serviceSettings, capability }: StatedSettings, { key, sizing_field, capability_field, in_capability }: Option, value: string): StatedSettings {
  const without = (map: Record<string, string> | undefined, name: string) => {
    const next = { ...map };
    delete next[name];
    return next;
  };
  if (in_capability && capability_field) return { sizing, serviceSettings, capability: { ...without(capability, capability_field), ...(value ? { [capability_field]: value } : {}) } };
  const kept = without(serviceSettings, key);
  return {
    sizing: sizing_field ? { ...without(sizing, sizing_field), ...(value ? { [sizing_field]: value } : {}) } : sizing,
    serviceSettings: sizing_field || !value ? kept : { ...kept, [key]: value },
    ...(capability && capability_field && capability_field in capability ? { capability: without(capability, capability_field) } : {}),
  };
}

// settingsOf is what the catalogue offers for a service, and whatever else the design states about it. A stated value
// nobody offers a choice for is shown too, so that nothing in the document is hidden.
export function settingsOf(offered: ServiceSettingOption[] = [], { serviceSettings }: StatedSettings): ServiceSettingOption[] {
  const others = Object.entries(serviceSettings ?? {}).filter(([key, value]) => value.trim() && !offered.some((o) => o.key === key));
  return [...offered, ...others.map(([key]) => ({ key, label: key.replaceAll("_", " "), values: [] }))];
}
