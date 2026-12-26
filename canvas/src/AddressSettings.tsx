import { useContext, useState } from "react";
import { NetworkHelpContext, partProblems, zoneNames } from "./networkHelp";
import { PartProblems } from "./PartProblems";
import type { ServiceEdge, ServiceNode } from "./serviceConfiguration";
import { useRegions } from "./useRegions";
import { Field, type ControlProps } from "./workloadFields";

// The range of a VPC or subnet and the zone of a subnet. The server has filled them in; here they can be changed. Any
// range and any zone can be typed, and what is wrong with it is said beside it.
export function AddressSettings({ node, nodes, edges, onChange }: {
  node: ServiceNode;
  nodes: ServiceNode[];
  edges: ServiceEdge[];
  onChange: (nodeID: string, patch: { availabilityZone?: string; cidrBlock?: string }) => void;
}) {
  const help = useContext(NetworkHelpContext);
  const subnet = node.data.serviceID === "aws_subnet";
  const invalid = (at: "range" | "zone") => partProblems(help.problems, node.id, at).some((p) => p.problem.level === "must_fix") || undefined;
  return <div data-testid="placement-editor" className="address-settings">
    <Field label="Address range" hint={help.ranges.get(node.id)}>
      {(control) => <input {...control} aria-invalid={invalid("range")} autoComplete="off" spellCheck={false} placeholder={subnet ? "For example, 10.0.1.0/24" : "For example, 10.0.0.0/16"}
        value={node.data.cidrBlock ?? ""} onChange={(e) => onChange(node.id, { cidrBlock: e.target.value })} />}
    </Field>
    <PartProblems id={node.id} at="range" />
    {subnet && <>
      <ZoneField value={node.data.availabilityZone ?? ""} regions={help.regions} inUse={zoneNames(node, { nodes, edges })} invalid={invalid("zone")} onChange={(zone) => onChange(node.id, { availabilityZone: zone })} />
      <PartProblems id={node.id} at="zone" />
    </>}
    {!subnet && <div className="button-row">
      <button type="button" onClick={() => help.onAddSubnet(node.id)}>+ Subnet</button>
      <button type="button" onClick={() => help.onAddZone(node.id)}>+ Subnets in another zone</button>
    </div>}
  </div>;
}

const OTHER = "\u0000other";

function ZoneField({ value, regions, inUse, invalid, onChange }: { value: string; regions: string[]; inUse: Map<string, string[]>; invalid?: true; onChange: (zone: string) => void }) {
  const { list } = useRegions();
  const [typing, setTyping] = useState(false);
  const mine = list.filter((r) => regions.includes(r.id)), zones = mine.flatMap((r) => r.zones);
  const note = mine.map((r) => r.zones_note).find(Boolean);
  const typed = typing || zones.length === 0;
  const others = (zone: string) => { const names = inUse.get(zone); return names ? `${zone}, with ${names.join(", ")}` : `${zone}, nothing in it yet`; };
  const input = (control?: ControlProps) => <input {...control} aria-label={control ? undefined : "Zone code"} aria-invalid={invalid} autoComplete="off" spellCheck={false} autoFocus={typing} placeholder="For example, eu-west-1a" value={value}
    onChange={(e) => onChange(e.target.value.trim())} />;
  return <Field label="Availability Zone" hint={typed ? undefined : note}>
    {(control) => zones.length === 0 ? input(control) : <>
      <select {...control} aria-invalid={invalid} value={typed ? OTHER : value} onChange={(e) => { const other = e.target.value === OTHER; setTyping(other); if (!other) onChange(e.target.value); }}>
        <option value="">Not chosen</option>
        {zones.map((zone) => <option key={zone} value={zone}>{others(zone)}</option>)}
        {value && !zones.includes(value) && <option value={value}>{value}</option>}
        <option value={OTHER}>Another zone…</option>
      </select>
      {typed && input()}
    </>}
  </Field>;
}
