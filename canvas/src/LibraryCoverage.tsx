import { useId } from "react";
import type { CloudCoverage } from "./api";

// One line on how much Preflight knows about the services in the library, in the server's numbers.
export function LibraryCoverage({ coverage, status, onRetry }: { coverage?: CloudCoverage; status: "loading" | "ready" | "failed"; onRetry: () => void }) {
  const id = useId();
  if (status === "loading" && !coverage) return <p className="library-coverage">Loading…</p>;
  if (status === "failed" || !coverage) return <p className="library-coverage" role="alert">Couldn&apos;t load what Preflight knows about these services. <button onClick={onRetry}>Retry</button></p>;
  return <div className="library-coverage" data-testid="library-coverage">
    <button className="library-coverage-line" aria-describedby={id}>{coverage.listed} services · {coverage.reviewed} with connection rules · {coverage.simulated} fully simulated</button>
    <span role="tooltip" id={id}>
      You can draw every service. Where we have connection rules, each arrow is checked against the AWS documentation. Fully simulated services also take part in tests: traffic, faults and cost.
    </span>
  </div>;
}
