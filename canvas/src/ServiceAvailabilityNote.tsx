import type { ServiceAvailability } from "./api";
import { Pages } from "./ConnectionPicker";
import { PageLink } from "./PageLink";
import { pageWords } from "./sourcePages";

// What AWS says about a service that it has ended, will end or has closed to new customers. The words are the server's.

// AvailabilityLine is the one sentence, with the page it comes from.
export function AvailabilityLine({ availability, id, className = "" }: { availability?: ServiceAvailability; id?: string; className?: string }) {
  if (!availability) return null;
  return <div className={`service-availability ${className}`} data-testid="service-availability" data-ended={!!availability.ended_on}>
    <span id={id}>{availability.summary}</span>{" "}
    {availability.sources[0] && <PageLink href={availability.sources[0].url} about="about this" className="nodrag nopan">{pageWords(availability.sources[0].url)}</PageLink>}
  </div>;
}

export function AvailabilityNote({ availability }: { availability?: ServiceAvailability }) {
  if (!availability) return null;
  return <section className="guide-card compact" role="note" data-testid="service-availability-note">
    <strong>{availability.summary}</strong>{availability.note && ` ${availability.note}`} You can still draw it. This changes no answer about your design.
    <Pages pages={availability.sources} checked={availability.sources[0]?.checked} />
  </section>;
}
