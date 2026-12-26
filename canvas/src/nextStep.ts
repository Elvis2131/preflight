// What to do next on the drawing, in one sentence, from what is there. It is a hint, and nothing has to be done this way.
export interface Drawn {
  vpcs: string[];
  // visibility is the server's answer about the subnet, once there is one.
  subnets: { name: string; visibility?: string }[];
  services: string[];
  arrows: number;
  // The design as it is now has a test result.
  tested: boolean;
}

export const DRAW_AN_ARROW = "Drag from a dot on one service to another to draw an arrow.";

export function nextStep({ vpcs, subnets, services, arrows, tested }: Drawn): string {
  if (tested) return "Click a service to see its settings, or an arrow to change it.";
  if (arrows > 0) return "Press Test design to see whether it works.";
  if (services.length > 1) return DRAW_AN_ARROW;
  if (services.length === 1) return `Drop the service that ${services[0]} sends data to.`;
  const open = subnets.filter((s) => s.visibility === "public").map((s) => s.name);
  if (open.length > 0) return `Drop a load balancer on the public subnet${open.length > 1 ? "s" : ""}, ${open.length > 1 ? `${open.slice(0, -1).join(", ")} and ${open.at(-1)}` : open[0]}.`;
  return subnets.length === 0 && vpcs.length > 0 ? `Drop a subnet in ${vpcs[0]}.` : "Drop a service in a subnet.";
}
