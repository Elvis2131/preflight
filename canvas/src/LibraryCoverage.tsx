import { useId } from "react";
import type { CloudCoverage } from "./api";

// One line on how much Preflight knows about the services in the library, in the server's numbers.
export function LibraryCoverage({ coverage, status, onRetry }: { coverage?: CloudCoverage; status: "loading" | "ready" | "failed"; onRetry: () => void }) {
  const id = useId();
  if (status === "loading" && !coverage) return <p className="library-coverage">Loading…</p>;
  if (status === "failed" || !coverage) return <p className="library-coverage" role="alert">Couldn&apos;t load what Preflight knows about these services. <button onClick={onRetry}>Retry</button></p>;
  return <div className="library-coverage" data-testid="library-coverage">
    <button className="library-coverage-line" aria-describedby={id}>{coverage.listed} services to draw · connections checked for {coverage.reviewed} · failures and cost for {coverage.simulated}</button>
    <span role="tooltip" id={id}>
      You can draw every service. For {coverage.reviewed} of them, each arrow is checked against the AWS documentation. {coverage.simulated} also take part in the traffic, failure and cost tests.
    </span>
  </div>;
}

// People look for the internet in the library. It is not a service of AWS, so say where it is stated.
export function LibraryHint({ query }: { query: string }) {
  if (!/^(the )?(internet|client|user|browser|visitor|customer)/.test(query)) return null;
  return <p className="library-hint" role="note">You do not draw the internet itself. To say what it calls in your design, add a traffic path in Workload.</p>;
}
