// PC-178: how much of a service the local lab (Floci) can actually exercise. The value
// is the server's answer from the provider registry, observed by a probe — this file only
// words it. Nothing is shown when the server did not say (offline fallback, directory-only
// services): an invented badge would be exactly the false impression this exists to prevent.

export type LocalCoverage = "not_emulated" | "api_only" | "real_backend";

export const LOCAL_COVERAGE_COPY: Record<LocalCoverage, { label: string; help: string }> = {
  real_backend: {
    label: "Runs locally",
    help: "The local environment runs a working copy of this service, so real requests can go through it on your machine.",
  },
  api_only: {
    label: "Set up locally, not run",
    help: "The local environment can create this service but sends no traffic through it. A local run shows that it was set up, not that it worked.",
  },
  not_emulated: {
    label: "Not testable locally",
    help: "The local environment does not have this service, so nothing about it can be tested on your machine.",
  },
};

// localCoverageOf narrows the wire value; anything unrecognised is treated as unknown.
export function localCoverageOf(value: string | undefined): LocalCoverage | undefined {
  return value === "real_backend" || value === "api_only" || value === "not_emulated" ? value : undefined;
}

export function LocalCoverageBadge({ coverage, compact = false }: { coverage: string | undefined; compact?: boolean }) {
  const level = localCoverageOf(coverage);
  if (!level) return null;
  const copy = LOCAL_COVERAGE_COPY[level];
  return (
    <span className={`local-coverage-badge ${compact ? "compact" : ""}`} data-testid="local-coverage-badge" data-coverage={level} title={copy.help}>
      {copy.label}
    </span>
  );
}
