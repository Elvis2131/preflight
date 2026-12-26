import type { ProjectSummary } from "./projects";
import { CARD_WIDTH, containerRank } from "./containment";
import { isConfigurationNode, type ServiceNode } from "./serviceConfiguration";

type Part = ProjectSummary["parts"][number];
const isService = (p: Part) => !isConfigurationNode({ data: { serviceID: p.service_id, nodeType: p.type } } as ServiceNode);
export const servicesIn = (p: ProjectSummary) => p.parts.filter(isService).length;

const MOST = 300;

// ProjectPicture is the drawing in small: its boxes and where its services stand.
export function ProjectPicture({ project }: { project: ProjectSummary }) {
  const boxes = project.network ? project.parts.filter((p) => containerRank(p.service_id) > 0 && p.width && p.height).sort((a, b) => containerRank(a.service_id) - containerRank(b.service_id)) : [];
  const drawn = [...boxes.map((p) => ({ p, w: p.width!, h: p.height!, box: true })), ...project.parts.filter(isService).map((p) => ({ p, w: CARD_WIDTH, h: 90, box: false }))].slice(0, MOST);
  if (drawn.length === 0) return <div className="project-picture" aria-hidden><span>Nothing drawn yet</span></div>;
  const left = Math.min(...drawn.map((d) => d.p.x)), top = Math.min(...drawn.map((d) => d.p.y));
  // One service alone is not blown up to fill the card.
  const w = Math.max(900, ...drawn.map((d) => d.p.x + d.w - left)), h = Math.max(500, ...drawn.map((d) => d.p.y + d.h - top));
  const pad = Math.max(w, h) * 0.05, wide = Math.max(...drawn.map((d) => d.p.x + d.w - left)), high = Math.max(...drawn.map((d) => d.p.y + d.h - top));
  return <div className="project-picture" aria-hidden>
    <svg viewBox={`${left - pad - (w - wide) / 2} ${top - pad - (h - high) / 2} ${w + 2 * pad} ${h + 2 * pad}`} preserveAspectRatio="xMidYMid meet">
      {drawn.map((d, i) => <rect key={i} className={d.box ? "picture-box" : "picture-service"} x={d.p.x} y={d.p.y} width={d.w} height={d.h} rx={d.box ? 16 : 14} />)}
    </svg>
  </div>;
}
