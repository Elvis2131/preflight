import type { Node } from "@xyflow/react";
import type { CanvasNodeData } from "./types";
import { settingsOf, statedValue, stateValue } from "./statedSettings";
import { SettingSelect } from "./SettingSelect";
import { useServiceCatalog } from "./useServiceCatalog";

// The settings the catalogue lists for a service, each as a choice.
export function ServiceSettings({ node, onChange }: { node: Node<CanvasNodeData>; onChange: (nodeID: string, settings: Pick<CanvasNodeData, "sizing" | "serviceSettings">) => void }) {
  const { entries, status, retry } = useServiceCatalog();
  if (!node.data.serviceID) return null;
  const settings = settingsOf(entries.find((e) => e.resource_type === node.data.serviceID)?.settings, node.data);
  if (settings.length === 0 && status !== "failed") return null;
  return <section className="service-settings" data-testid="service-settings">
    <h3>Service options</h3>
    {settings.length > 0 && <p className="setting-help">What Preflight can check about connections depends on these. Leave one as Not stated if you don&apos;t know.</p>}
    {settings.map((option) => <SettingSelect key={option.key} label={option.label} stated={statedValue(node.data, option)} values={option.values}
      onChange={(value) => onChange(node.id, stateValue(node.data, option, value))} />)}
    {status === "failed" && <p className="setting-help" role="alert">Couldn&apos;t load this service&apos;s settings just now. <button onClick={retry}>Retry</button></p>}
  </section>;
}
