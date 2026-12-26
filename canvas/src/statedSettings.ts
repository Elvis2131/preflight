import type { ServiceSettingOption } from "./api";
import type { CanvasNodeData } from "./types";

// A setting is a fact about a service that changes what it can connect to. The server's catalogue says which ones a
// service has. These read and write what the design states for one, and leave everything else alone.

export const NOT_STATED = "Not stated";

type Settings = Pick<CanvasNodeData, "sizing" | "serviceSettings">;

// statedValue is what the design says, or "". A value given in the sizing wins, as it does on the server.
export function statedValue({ sizing, serviceSettings }: Settings, option: Pick<ServiceSettingOption, "key" | "sizing_field">): string {
  return (option.sizing_field && sizing?.[option.sizing_field]?.trim()) || serviceSettings?.[option.key]?.trim() || "";
}

// offeredValue is the offered value that means the stated one, or the stated one itself: a design can hold a value
// this list does not have, and it must stay visible.
export function offeredValue(stated: string, values: { value: string }[]): string {
  return values.find((v) => v.value.toLowerCase() === stated.toLowerCase())?.value ?? stated;
}

// stateValue writes one setting, in the place it belongs, and removes the other copy. "" takes it out.
export function stateValue({ sizing, serviceSettings }: Settings, { key, sizing_field }: Pick<ServiceSettingOption, "key" | "sizing_field">, value: string): Settings {
  const without = (map: Record<string, string> | undefined, name: string) => {
    const next = { ...map };
    delete next[name];
    return next;
  };
  const kept = without(serviceSettings, key);
  return {
    sizing: sizing_field ? { ...without(sizing, sizing_field), ...(value ? { [sizing_field]: value } : {}) } : sizing,
    serviceSettings: sizing_field || !value ? kept : { ...kept, [key]: value },
  };
}

// settingsOf is what the catalogue offers for a service, and whatever else the design states about it. A stated value
// nobody offers a choice for is shown too, so that nothing in the document is hidden.
export function settingsOf(offered: ServiceSettingOption[] = [], { serviceSettings }: Settings): ServiceSettingOption[] {
  const others = Object.entries(serviceSettings ?? {}).filter(([key, value]) => value.trim() && !offered.some((o) => o.key === key));
  return [...offered, ...others.map(([key]) => ({ key, label: key.replaceAll("_", " "), values: [] }))];
}
