import { useCallback, useMemo, useState, type SetStateAction } from "react";
import type { Node } from "@xyflow/react";
import type { CanvasNodeData } from "./types";
import { addStep, drawnServices, emptyWorkloadFormValue, namesOf, stepsOf, TAB_OF, onDrawing, type WorkloadField, type WorkloadFormValue, type WorkloadTab } from "./workloadModel";

// useWorkloadPanel holds the Workload drawer's state: what is typed, whether it is open and where, and the path
// that clicks on the drawing add steps to.
export function useWorkloadPanel(nodes: Node<CanvasNodeData>[], canEdit: boolean) {
  const [typed, setWorkloadForm] = useState<WorkloadFormValue>(emptyWorkloadFormValue);
  const [showWorkloadForm, setShow] = useState(false);
  const [tab, setTab] = useState<WorkloadTab>("targets");
  const [focus, setFocus] = useState<{ field: WorkloadField } | null>(null);
  const [picking, setPicking] = useState<number | null>(null);
  const [notAStep, setNotAStep] = useState<string | null>(null);

  // Moving a card changes nodes but nothing this form reads.
  const drawn = JSON.stringify(nodes.map((n) => ({ id: n.id, data: { label: n.data.label, nodeType: n.data.nodeType, serviceID: n.data.serviceID } })));
  const services = useMemo(() => drawnServices(JSON.parse(drawn)), [drawn]);
  // workloadForm is what everything outside the form reads.
  const workloadForm = useMemo(() => onDrawing(typed, namesOf(services)), [typed, services]);

  const pickingPath = canEdit && showWorkloadForm && tab === "traffic" ? picking : null;
  const pick = useCallback((index: number | null) => { setPicking(index); setNotAStep(null); }, []);
  // Closing the drawer or leaving the tab ends the picking: its Done button is gone.
  const setShowWorkloadForm = useCallback((open: SetStateAction<boolean>) => { setShow(open); setFocus(null); pick(null); }, [pick]);
  const onTab = useCallback((next: WorkloadTab) => { setTab(next); pick(null); }, [pick]);

  // replaceWorkload is for another design. A path being picked for the last one is not on it.
  const replaceWorkload = useCallback((next: WorkloadFormValue) => { setWorkloadForm(next); pick(null); }, [pick]);

  // pickStep takes a click on the drawing while a path is being picked, and says whether it did.
  const pickStep = (id: string): boolean => {
    if (pickingPath === null) return false;
    const service = services.find((s) => s.id === id);
    if (service?.isStep) setWorkloadForm((v) => addStep(v, pickingPath, id));
    setNotAStep(service && !service.isStep ? service.name : null);
    return true;
  };
  const pickedSteps = new Map(pickingPath === null || !typed.journeyRows[pickingPath] ? [] : stepsOf(typed.journeyRows[pickingPath]).map((id, i) => [id, i + 1]));

  // openWorkload opens the drawer at one field, for a message that says what is missing.
  const openWorkload = (field: WorkloadField) => {
    onTab(TAB_OF[field]);
    setShowWorkloadForm(true);
    setFocus({ field });
  };

  return {
    workloadForm, setWorkloadForm, replaceWorkload, showWorkloadForm, setShowWorkloadForm, openWorkload, services, pickingPath, pickStep, pickedSteps,
    formProps: { value: typed, onChange: setWorkloadForm, services, tab, onTab, focus, picking: pickingPath, onPick: pick, notAStep },
  };
}
