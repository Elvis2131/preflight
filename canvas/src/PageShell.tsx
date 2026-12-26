import type { ReactNode } from "react";
import { PreflightMark } from "./PreflightMark";
import { ThemeToggle } from "./ThemeToggle";

// The frame of the pages without a drawing.
export function PageShell({ children, back }: { children: ReactNode; back?: boolean }) {
  return <div className="page-shell">
    <header className="workspace-header">
      <PreflightMark />
      <strong>Preflight</strong>
      {back && <a className="button-link" href="#/">All projects</a>}
      <ThemeToggle />
    </header>
    <main className="page-body">{children}</main>
  </div>;
}
