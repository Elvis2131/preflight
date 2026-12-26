package templates

import (
	"encoding/json"
	"fmt"
	"strings"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers"
)

// FailureFault is the one declared fault each template's failure-mode fixture is
// derived under — chosen per template (see failureTargets) and never random.
type FailureFault = core.Fault

// failureTargets names, per template, the node whose loss the failure-mode fixture
// records: the stateful/entry component whose loss the template exists to survive or
// expose. A template with no entry here has no failure fixture and the test fails — a
// template without at least one failure-mode result is not shippable (the Card's rule).
var failureTargets = map[string]string{
	"three-tier-vpc":         "aws_db_instance.db",
	"serverless-api":         "aws_lambda_function.handler",
	"event-driven":           "aws_lambda_function.consumer",
	"local-orders-api":       "aws_lambda_function.api",
	"simple-aws-network":     "aws_instance.simple",
	"enterprise-aws-network": "aws_eks_cluster.production",
}

// Derived is everything generated from a template's inputs by the real pipeline.
type Derived struct {
	IR       []byte
	Findings []byte
	Failure  []byte
}

// Derive runs a template through the production canvas path — ingest.IngestCanvas, then
// core.BuildFindings, core.ReviewConnections and core.Simulate — and returns the exact bytes a fixture holds.
// registry and cat are the provider mappings and the service catalogue the server itself would load.
func Derive(id string, registry providers.Registry, cat core.ServiceCatalogue) (Derived, error) {
	t, err := Load(id)
	if err != nil {
		return Derived{}, err
	}
	return DeriveFrom(t, registry, cat)
}

// DeriveFrom is Derive over an already-loaded Template — the seam that lets a test
// tamper with an input and prove the byte comparison against the fixture really bites.
func DeriveFrom(t Template, registry providers.Registry, cat core.ServiceCatalogue) (Derived, error) {
	id := t.Meta.ID
	res, err := ingest.IngestCanvas(t.Canvas, registry, 1)
	if err != nil {
		return Derived{}, err
	}
	if res.IR == nil {
		return Derived{}, fmt.Errorf("template %q is too small to check: it is missing %s", id, strings.Join(res.Insufficient.Missing, ", "))
	}
	return DeriveFromIR(id, res.IR, cat, t.Workload)
}

// DeriveFromIR runs the findings and failure-mode half of the pipeline over an IR that
// came from anywhere — PC-164's round trip feeds it the IR of a generated bundle
// re-ingested through ingest.Ingest, and compares the bytes against the same fixtures.
func DeriveFromIR(id string, ir *core.IR, cat core.ServiceCatalogue, workload core.Workload) (Derived, error) {
	target, ok := failureTargets[id]
	if !ok {
		return Derived{}, fmt.Errorf("template %q has no failure-mode target registered", id)
	}
	return DeriveFault(ir, cat, workload, core.Fault{Type: "node_loss", Target: target})
}

// DeriveFault is the same for any design and any fault, so a design that is no template can be compared too.
func DeriveFault(ir *core.IR, cat core.ServiceCatalogue, workload core.Workload, fault core.Fault) (Derived, error) {
	prov := core.NewProvenance(core.KindDerived, "template-fixture")
	failure := core.Simulate(ir, cat, workload, []core.Fault{fault}, prov)

	var err error
	d := Derived{}
	if d.IR, err = marshal(ir); err != nil {
		return d, err
	}
	findings := append(core.BuildFindings(ir, cat, workload), core.ReviewConnections(ir, cat, workload, nil).Findings()...)
	if d.Findings, err = marshal(findings); err != nil {
		return d, err
	}
	if d.Failure, err = marshal(failure); err != nil {
		return d, err
	}
	return d, nil
}

func marshal(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}
