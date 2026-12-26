import { Field } from "./workloadFields";
import { capacityProblem, carriesTraffic, typeCapacity, typeCapacityLabel, withServiceCapacity, type DrawnService, type WorkloadFormValue } from "./workloadModel";

export const COPIES_ARE_NOT_CAPACITY = "Enter what you measured. The number of copies is not capacity, so nothing is worked out from it.";

interface Props {
  service: DrawnService;
  value: WorkloadFormValue;
  onChange: (v: WorkloadFormValue) => void;
}

// ServiceCapacity is one service's own capacity: a row in the Workload drawer, and the same field in its settings.
export function ServiceCapacity({ service, value, onChange, label = service.name, help }: Props & { label?: string; help?: string }) {
  const text = value.nodeCapacity[service.id] ?? "";
  const ofType = typeCapacity(value, service.nodeType);
  const who = ofType && (typeCapacityLabel(ofType.key) ?? ofType.key).replace(/^For/, "for");
  return (
    <div className="workload-capacity" data-testid={`capacity-${service.id}`}>
      <Field label={label} problem={capacityProblem(text)}
        hint={[ofType && (text.trim() === "" ? `Uses ${ofType.valueText}, set ${who}.` : `Used instead of the ${ofType.valueText} set ${who}.`), help].filter(Boolean).join(" ")}>
        {(control) => <div className="workload-unit">
          <input {...control} inputMode="decimal" value={text} placeholder="Not known" onChange={(e) => onChange(withServiceCapacity(value, service.id, e.target.value))} />
          <span>requests per second</span>
        </div>}
      </Field>
    </div>
  );
}

// InspectorCapacity is the field in a service's settings. A part of the network that carries no traffic has none.
export function InspectorCapacity(props: Omit<Props, "service"> & { service?: DrawnService }) {
  const { service, value, onChange } = props;
  if (!service || !carriesTraffic(service, value)) return null;
  return (
    <div className="inspector-capacity">
      <ServiceCapacity service={service} value={value} onChange={onChange} label="How much can it handle?" help={COPIES_ARE_NOT_CAPACITY} />
    </div>
  );
}
