// sinceThen says when a project was changed, the way people say it.
export function sinceThen(at: string, now = new Date()): string {
  const then = new Date(at), minutes = Math.floor((now.getTime() - then.getTime()) / 60_000);
  if (Number.isNaN(minutes)) return "";
  if (minutes < 1) return "Changed just now";
  if (minutes < 60) return `Changed ${minutes === 1 ? "1 minute" : `${minutes} minutes`} ago`;
  const time = then.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  const day = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime(), days = Math.round((day(now) - day(then)) / 86_400_000);
  if (days <= 0) return `Changed today at ${time}`;
  if (days === 1) return `Changed yesterday at ${time}`;
  return `Changed on ${then.toLocaleDateString(undefined, { day: "numeric", month: "long", ...(then.getFullYear() === now.getFullYear() ? {} : { year: "numeric" }) })}`;
}
