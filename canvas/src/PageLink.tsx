import type { ReactNode } from "react";

// A page somebody else wrote. It is a link, so its address can be copied, and it looks like a button.
export function PageLink({ href, children, about, title, className = "" }: { href: string; children: ReactNode; about?: string; title?: string; className?: string }) {
  return <a className={`button-link quiet-action ${className}`.trimEnd()} href={href} target="_blank" rel="noreferrer" title={title}>
    {children}<span className="visually-hidden">{about && ` ${about}`} (opens in a new tab)</span></a>;
}
