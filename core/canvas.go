package core

import (
	"maps"
	"slices"
	"strings"
)

// CanvasDocument is the wire contract a canvas UI posts to become an assessable
// architecture (PC-86) — the SIXTH frozen contract, given the same treatment as the
// five PC-7 already froze (IR, provenance, workload, finding, ADR): generated into
// contracts/canvas.schema.json from this exact struct, versioned independently per
// Design §5.
//
// This is a deliberate decision, not deferred to "whatever serialize.ts happens to
// emit": canvas/src/types.ts's own CanvasDocument is now the MIRROR of this struct
// (the same relationship core/ir.go's NodeType/EdgeType already has with
// canvas/src/goldenVocabulary.ts — one source of truth, mirrored deliberately, not
// redefined) rather than the reverse. Without this, a future ticket (PC-87 adding
// capability structure, for instance) could change what the canvas emits with
// nothing on this side noticing until a real request failed oddly — exactly the
// class of silent producer/consumer drift this codebase has already found and fixed
// twice (the FailoverMechanismNone sentinel mismatch, PC-14; the BuildScorecard/
// ComputeDelta not_assessable exclusion, PC-83). A frozen, tested contract is the
// cheaper fix, paid once, rather than a repeat of that same class of bug at a third
// boundary.
type CanvasNode struct {
	ID    string   `json:"id" validate:"required" jsonschema:"required,minLength=1"`
	Type  NodeType `json:"type" validate:"required,oneof=compute container_workload managed_database cache load_balancer queue/stream object_store dns network_boundary identity external_dependency" jsonschema:"required"`
	Label string   `json:"label" validate:"required" jsonschema:"required,minLength=1"`

	// Capability: free-form string key/value pairs entered via the canvas UI.
	// Deliberately untyped at this contract's current version — PC-87 (the NFR form)
	// and a later capability-editing ticket own giving these real, per-node-type
	// structure and validation against workload.schema.json's own semantics. A
	// future version of THIS contract (canvas.schema.json bumped, per
	// contracts/CHANGELOG.md's own convention) is where that structure would land,
	// not a silent, undocumented shape change.
	Capability map[string]string `json:"capability" jsonschema:"description=Free-form capability key/value pairs entered via the canvas UI. Untyped in this contract version — see CanvasNode's own doc comment."`

	// Sizing is PC-110's own addition — the Design inspector's sizing fields
	// (instance type/class, count, storage), same free-form string-map shape as
	// Capability above and for the same reason: this contract's current version
	// keeps canvas-entered values untyped, with real structure/validation living in
	// ingest/canvas.go's own translation into core.Sizing (PC-115's typed IR field).
	// Keys are core.Sizing's own canonical field names (instance_type, count,
	// instance_class, allocated_storage_gb, storage_type, cache_node_type,
	// load_balancer_type, task_cpu, task_memory) — never a provider-specific
	// Terraform attribute name, the same "the palette IS the golden vocabulary"
	// reasoning CanvasNode.Type itself already follows. A blank/absent key means
	// that sizing fact is unknown for this node, never a guessed default — the Cost
	// Engine (PC-117) reports cost_unknown for it, exactly as it does for a
	// Terraform-ingested node missing the same fact.
	Sizing map[string]string `json:"sizing,omitempty" jsonschema:"description=Free-form sizing key/value pairs entered via the canvas UI Design inspector (PC-110). Keys are core.Sizing's own canonical field names. Blank/absent means unknown, never defaulted — the Cost Engine reports cost_unknown for that dimension."`

	// ServiceID is PC-136's own addition: which service the architect chose for this node. Either a real
	// provider Terraform resource_type (e.g. "aws_db_instance", "aws_lambda_function") — the SAME key
	// providers.Registry is keyed by for the Terraform ingest path — or, since canvas 1.9.0, the identity of a
	// service listed in the palette's directory with no such type ("aws_service:athena"). CanvasNode.Type alone
	// is a structural category, not a specific service: "compute" cannot distinguish EC2 from Lambda. It
	// reaches the IR as Node.Service. Absent or a value with no registry entry (or one whose own NodeType
	// disagrees with this node's declared Type) leaves capability_level unresolved, exactly as an
	// out-of-vocabulary Terraform resource would — never guessed, never defaulted (I4).
	ServiceID string `json:"service_id,omitempty" jsonschema:"description=Which service this node is: a provider resource_type (e.g. aws_db_instance) or a directory identity (e.g. aws_service:athena). Naming a service does not claim Preflight models it: one it has no mapping for has no capability_level."`

	// ServiceSettings are design facts that change what the service can connect to. A blank value means not
	// stated. A load balancer's type is stated once, in Sizing["load_balancer_type"], which ingest reads here too.
	ServiceSettings map[string]string `json:"service_settings,omitempty" jsonschema:"description=Design facts that change what this service can connect to: engine (a database or a cache or a message broker) or deployment (a cache: node_based or serverless) or client_authentication (a Kafka cluster: iam or scram or tls or plaintext) or vpc_attached (a function or an OpenSearch domain: true or false). A private endpoint (aws_vpc_endpoint) states here what it is for: service_name and vpc_endpoint_type and private_dns_enabled; and policy (its endpoint policy as JSON text; absent means the provider's default). A VPC (aws_vpc) states here whether names in it can lead to an endpoint: enable_dns_hostnames and enable_dns_support (true or false). Blank or absent means not stated. State a load balancer's type in sizing.load_balancer_type instead; it is read as this setting and wins over a value given here. Needs a service_id."`

	// SecurityGroupRules is PC-137's own addition: real, structured Security Group
	// rules the architect authored on this node — mirrors ingest/securitygroups.go's
	// own normalized rule shape exactly (direction, protocol, from_port/to_port,
	// cidr_blocks, source_security_group), the same shape core.SecurityGroupProfile
	// already reads back out of RawAttributes["security_group_rules"] for a
	// Terraform-ingested SG. A structured list, not a string map like Capability/
	// Sizing above — a rule is not a flat key/value pair, it is itself a small
	// record (PC-112's own SGRule shape, unavoidably plural: a security group is
	// exactly a LIST of these). A component is attached to a security group the
	// same way Terraform ingest already represents it: a depends_on edge from the
	// component to this node — no new edge type, no new attachment mechanism.
	SecurityGroupRules []CanvasSecurityGroupRule `json:"security_group_rules,omitempty" jsonschema:"description=Security Group rules authored on this node (PC-137) — mirrors ingest/securitygroups.go's own normalized rule shape. A component attaches to this security group via a depends_on edge exactly as the Terraform ingest path already represents SG attachment."`

	// AvailabilityZone and CIDRBlock are PC-105's own addition — real placement
	// facts for the VPC/subnet containers. They are stamped onto RawAttributes under
	// the SAME keys ("availability_zone", "cidr_block") the Terraform ingest path
	// already uses for aws_subnet/aws_vpc, so every downstream reader (zone-kill
	// blast radius, cross-AZ cost, NACL/SG CIDR matching) sees one IR shape from
	// both producers. The Region ⊃ AZ nesting is NOT a node: in the IR an AZ is an
	// attribute of a subnet (exactly as in Terraform), and a Region is
	// Workload.Regions — so the canvas's visual AZ/Region grouping writes these
	// attributes instead of inventing nodes the Terraform path has no equivalent for.
	// Absent means unknown, never defaulted (I4).
	// Routes is PC-138's own addition: the routes authored on a ROUTE TABLE node. Each
	// becomes a routes_to edge from this node to the route's target, carrying
	// destination_cidr and target_kind in its RawAttributes — the same edge shape
	// ingest/routes.go produces for Terraform, so one routing engine reads both. A subnet
	// is associated with a route table by a depends_on edge from the subnet to it (as in
	// Terraform ingest). Only internet-gateway and NAT-gateway targets are modelled; any
	// other target kind is rejected by the server (invalid_network_controls), never
	// silently treated as a blackhole or as success (PC-111's own rule).
	Routes []CanvasRoute `json:"routes,omitempty" validate:"dive" jsonschema:"description=Routes authored on a route table node (PC-138): destination CIDR to a target node. Only internet-gateway and NAT-gateway targets are modelled."`

	// NACLRules is PC-139's own addition: the ordered rules authored on a NETWORK ACL
	// node, stamped onto RawAttributes["nacl_rules"] in the exact shape
	// ingest/nacl.go's normalizeNACLRule produces for Terraform. A subnet is associated
	// with a NACL by a depends_on edge from the subnet to it. A NACL with no rule at all
	// is "not authored" (the key is left unset), never an implied allow-all or deny-all.
	NACLRules []CanvasNACLRule `json:"nacl_rules,omitempty" validate:"dive" jsonschema:"description=Network ACL rules authored on a NACL node (PC-139), evaluated lowest rule number first. A subnet attaches via a depends_on edge."`

	// AppLink is PC-168's own addition: which Dockerfile builds the service that runs in this
	// compute or container box. It is NOT an IR fact: ingest ignores it, so assessment results
	// are identical with or without it (tested), and generate ignores it. It exists so the
	// link survives a save, a reload and an export of the design. It never carries a secret:
	// a private repo's token is referenced by the NAME of an environment variable only.
	AppLink *CanvasAppLink `json:"app_link,omitempty" validate:"omitempty" jsonschema:"description=Which Dockerfile builds the service that runs in this compute or container box (PC-168). Not an IR fact: assessment ignores it. A private repo's token is referenced by environment variable NAME only, never carried here."`

	AvailabilityZone string `json:"availability_zone,omitempty" jsonschema:"description=The Availability Zone a subnet resides in (e.g. eu-west-1a) — one value, since a subnet cannot span zones. Absent means unknown."`
	CIDRBlock        string `json:"cidr_block,omitempty" jsonschema:"description=IPv4 CIDR block of a VPC or subnet. Absent means unknown."`
}

// CanvasSecurityGroupRule is one Security Group rule authored on the canvas — the
// wire-shape counterpart to ingest/securitygroups.go's own normalizeSGRule output
// map, typed here instead of left as map[string]any because this is
// architect-entered, user-facing input (unlike RawAttributes' own internal carrier
// role), where real validation (a direction that IS "ingress"/"egress", a required
// protocol) is worth having at the contract boundary.
type CanvasSecurityGroupRule struct {
	Direction string `json:"direction" validate:"required,oneof=ingress egress" jsonschema:"required,enum=ingress,enum=egress"`
	Protocol  string `json:"protocol" validate:"required" jsonschema:"required,description=tcp / udp / icmp / -1 (AWS's own all-protocols sentinel)."`
	FromPort  int    `json:"from_port,omitempty"`
	ToPort    int    `json:"to_port,omitempty"`

	// CIDRBlocks and SourceSecurityGroup are mutually exclusive rule-source shapes,
	// exactly as AWS's own real Security Group rules are (a CIDR-sourced rule or an
	// SG-referencing rule, never both) — mirrors core.SGRule's own CIDRs/SourceSG
	// split. SourceSecurityGroup is another canvas node's own ID (a plain string
	// match against SG node IDs, the same mechanism a Terraform-ingested
	// aws_security_group_rule's source_security_group_id reference already reduces
	// to by the time it reaches core.SGRule.SourceSG).
	CIDRBlocks          []string `json:"cidr_blocks,omitempty"`
	SourceSecurityGroup string   `json:"source_security_group,omitempty"`
}

// CanvasRoute is one route authored on a route table node (PC-138).
type CanvasRoute struct {
	DestinationCIDR string `json:"destination_cidr" validate:"required" jsonschema:"required,minLength=1,description=IPv4 CIDR the route matches, e.g. 0.0.0.0/0."`
	// Target is another canvas node's own ID — an internet gateway or a NAT gateway.
	Target string `json:"target" validate:"required" jsonschema:"required,minLength=1"`
}

// CanvasNACLRule is one network ACL rule authored on the canvas (PC-139) — the wire-shape
// counterpart to ingest/nacl.go's normalizeNACLRule output, typed here because it is
// architect-entered input. Action is "allow" or "deny"; ingest turns it into the same
// boolean Terraform's rule_action produces.
type CanvasNACLRule struct {
	Direction string `json:"direction" validate:"required,oneof=ingress egress" jsonschema:"required,enum=ingress,enum=egress"`
	Number    int    `json:"number" validate:"gte=1,lte=32766" jsonschema:"required,minimum=1,maximum=32766,description=Positive integer 1-32766 (EC2 CreateNetworkAclEntry: 32767-65535 is reserved for internal use — the catch-all deny lives there and is engine-owned, never authored). Rules are evaluated in ascending order; the first match applies."`
	Protocol  string `json:"protocol" validate:"required" jsonschema:"required,description=tcp / udp / icmp / -1 (all protocols)."`
	FromPort  int    `json:"from_port,omitempty"`
	ToPort    int    `json:"to_port,omitempty"`
	CIDRBlock string `json:"cidr_block" validate:"required" jsonschema:"required,description=Source (ingress) or destination (egress) CIDR."`
	Action    string `json:"action" validate:"required,oneof=allow deny" jsonschema:"required,enum=allow,enum=deny"`
}

type CanvasEdge struct {
	ID   string   `json:"id" validate:"required" jsonschema:"required,minLength=1"`
	Type EdgeType `json:"type" validate:"required,oneof=depends_on routes_to reads/writes authenticates_via replicates_to contained_in" jsonschema:"required"`
	From string   `json:"from" validate:"required" jsonschema:"required,minLength=1"`
	To   string   `json:"to" validate:"required" jsonschema:"required,minLength=1"`

	// Purpose says what the connection is for. Absent means not stated, never a guess.
	Purpose ConnectionPurpose `json:"purpose,omitempty" validate:"omitempty,oneof=request event log_or_export replication administration" jsonschema:"enum=request,enum=event,enum=log_or_export,enum=replication,enum=administration,description=What the connection is for. Absent means not stated."`
}

type CanvasDocument struct {
	Nodes []CanvasNode `json:"nodes" validate:"dive" jsonschema:"required"`
	Edges []CanvasEdge `json:"edges" validate:"dive" jsonschema:"required"`
}

// Trimmed is the document without the spaces that came along when an address range was pasted. Nothing else changes.
func (d CanvasDocument) Trimmed() CanvasDocument {
	d.Nodes = slices.Clone(d.Nodes)
	for i := range d.Nodes {
		n := &d.Nodes[i]
		n.CIDRBlock, n.Routes, n.NACLRules, n.SecurityGroupRules = strings.TrimSpace(n.CIDRBlock), slices.Clone(n.Routes), slices.Clone(n.NACLRules), slices.Clone(n.SecurityGroupRules)
		if n.Sizing = maps.Clone(n.Sizing); n.Sizing != nil {
			for k, v := range n.Sizing {
				n.Sizing[k] = strings.TrimSpace(v)
			}
		}
		for k := range n.Routes {
			n.Routes[k].DestinationCIDR = strings.TrimSpace(n.Routes[k].DestinationCIDR)
		}
		for k := range n.NACLRules {
			n.NACLRules[k].CIDRBlock = strings.TrimSpace(n.NACLRules[k].CIDRBlock)
		}
		for k := range n.SecurityGroupRules {
			ranges := slices.Clone(n.SecurityGroupRules[k].CIDRBlocks)
			for m := range ranges {
				ranges[m] = strings.TrimSpace(ranges[m])
			}
			n.SecurityGroupRules[k].CIDRBlocks = ranges
		}
	}
	return d
}

// Validate checks this CanvasDocument against the same struct tags
// contracts/canvas.schema.json is generated from.
func (d CanvasDocument) Validate() error {
	return validate.Struct(d)
}

// CanvasAppLink links a canvas box to the Dockerfile that builds the service running there
// (PC-168). Local sources come first (no credentials); GitHub is the second.
type CanvasAppLink struct {
	Source CanvasAppSource `json:"source" validate:"required" jsonschema:"required"`
	// Dockerfile is the path to the Dockerfile, relative to the source root.
	Dockerfile string `json:"dockerfile" validate:"required" jsonschema:"required,minLength=1,description=Path to the Dockerfile relative to the source root. Never absolute, never leaving the root."`
	// Context is the Docker build context, relative to the source root; empty means the root.
	Context string `json:"context,omitempty" jsonschema:"description=Docker build context relative to the source root. Empty means the root."`
	// EnvMap renames the variables Preflight injects into this app's container (PC-169): key is
	// Preflight's name (PREFLIGHT_QUEUE_JOBS_URL), value the name the app already reads
	// (JOBS_QUEUE_URL). The app gets both. Names only: a value is never carried here.
	EnvMap map[string]string `json:"env_map,omitempty" jsonschema:"description=Maps a Preflight-injected variable name (PREFLIGHT_...) to the name this app already reads. The app receives both. Names only; never a value."`
}

// CanvasAppSource says where the app code is. Kind "local" uses Path; kind "github" uses Repo,
// optionally Ref and TokenEnv.
type CanvasAppSource struct {
	Kind string `json:"kind" validate:"required,oneof=local github" jsonschema:"required,enum=local,enum=github"`
	// Path is a folder on the machine running Preflight (kind local).
	Path string `json:"path,omitempty" jsonschema:"description=Folder containing the app (kind local)."`
	// Repo is owner/name or an https://github.com/ URL (kind github).
	Repo string `json:"repo,omitempty" jsonschema:"description=owner/name or an https://github.com/owner/name URL (kind github). A URL carrying credentials is rejected."`
	Ref  string `json:"ref,omitempty" jsonschema:"description=Branch or tag to build (kind github). Empty means the default branch."`
	// TokenEnv is the NAME of an environment variable holding a token for a private repo. The
	// token is read from the runner's environment when needed and is never stored in a design.
	TokenEnv string `json:"token_env,omitempty" jsonschema:"description=NAME of an environment variable holding a private-repo token (kind github). The token itself is never carried in a design."`
}
