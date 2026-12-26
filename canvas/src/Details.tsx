// What the server sent, kept out of the answer: component ids, the name of the check, raw values.
export function Details({ value, children }: { value: unknown; children?: React.ReactNode }) {
  return <details className="simulation-diagnostics"><summary>Details</summary>{children}<code>{JSON.stringify(value, null, 2)}</code></details>;
}
