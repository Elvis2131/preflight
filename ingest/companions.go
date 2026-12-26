package ingest

import (
	"cmp"
	"encoding/json"
	"maps"

	"preflight/core"
	"preflight/providers"
)

// This file reads the resources AWS puts between two things a design joins, or beside the one it draws. The generator
// writes them for a drawing (generate/compute.go, cluster.go), and people write them by hand.

// buildInstanceProfileEdges joins an instance to the role it uses. "Amazon EC2 uses an instance profile as a container for
// an IAM role [...] An instance profile can contain only one IAM role" (Amazon EC2 User Guide,
// docs.aws.amazon.com/AWSEC2/latest/UserGuide/iam-roles-for-amazon-ec2.html, fetched 2026-12-26).
func buildInstanceProfileEdges(parsed []ParsedResource, byKey map[string]ParsedResource, registry providers.Registry) []core.Edge {
	var edges []core.Edge
	for _, r := range parsed {
		named, ok := soleReference(r, "iam_instance_profile")
		if !ok || named.ResourceType != "aws_iam_instance_profile" || !nodeWillExist(ResourceRef{ResourceType: r.Type, ResourceName: r.Name}, byKey, registry) {
			continue
		}
		profile := byKey[named.Key()]
		role, ok := soleReference(profile, "role")
		if !ok || !nodeWillExist(role, byKey, registry) {
			continue
		}
		edges = append(edges, core.Edge{
			ID: r.Key() + "->" + role.Key() + " (via " + profile.Key() + ")", Type: core.EdgeTypeAuthenticatesVia,
			From: r.Key(), To: role.Key(), Resolution: core.ResolutionKnown,
			Provenance: core.NewProvenance(core.KindStated, sourceRef(profile)),
		})
	}
	return edges
}

// mergeClusterInstanceSizing puts the class of a cluster's instances on the cluster, as mergeEKSNodeGroupSizing does for
// nodes. Instances that differ, or one that cannot be read, give no answer.
func mergeClusterInstanceSizing(nodes []core.Node, parsed []ParsedResource) {
	classes := map[string][]string{}
	for _, r := range parsed {
		if r.Type != "aws_rds_cluster_instance" {
			continue
		}
		if cluster, ok := soleReference(r, "cluster_identifier"); ok {
			class, _ := r.Attributes["instance_class"].(string)
			classes[cluster.Key()] = append(classes[cluster.Key()], class)
		}
	}
	for i := range nodes {
		all := classes[nodes[i].ID]
		if len(all) == 0 || all[0] == "" {
			continue
		}
		same := true
		for _, class := range all {
			same = same && class == all[0]
		}
		if !same {
			continue
		}
		if nodes[i].Sizing == nil {
			nodes[i].Sizing = &core.Sizing{}
		}
		nodes[i].Sizing.InstanceClass = &all[0]
	}
}

const bucketEncryptionType = "aws_s3_bucket_server_side_encryption_configuration"

// mergeBucketEncryption puts the encryption of a bucket on the bucket. In Terraform it is a resource of its own, and to have one
// is to state it: the provider takes none without a rule, and Amazon S3 has no rule that turns encryption off ("Amazon S3 now
// applies server-side encryption with Amazon S3 managed keys (SSE-S3) as the base level of encryption for every bucket in
// Amazon S3.", Amazon S3 User Guide, default-bucket-encryption.html, fetched 2026-12-26).
func mergeBucketEncryption(nodes []core.Node, parsed []ParsedResource) {
	encrypted := map[string]bool{}
	for _, r := range parsed {
		if bucket, ok := soleReference(r, "bucket"); ok && r.Type == bucketEncryptionType {
			encrypted[bucket.Key()] = true
		}
	}
	for i := range nodes {
		if !encrypted[nodes[i].ID] {
			continue
		}
		raw := maps.Clone(nodes[i].RawAttributes)
		if raw == nil {
			raw = map[string]any{}
		}
		raw["server_side_encryption"] = true
		nodes[i].RawAttributes = raw
		if nodes[i].Capability == nil {
			nodes[i].Capability = &core.CapabilityModel{}
		}
		assignCapabilityField(nodes[i].Capability, "server_side_encryption", true)
	}
}

// annotateSizing puts back the sizes the design states and no resource argument can. An argument wins over the note.
func annotateSizing(have *core.Sizing, stated []AnnotationSetting) *core.Sizing {
	values := make(map[string]string, len(stated))
	for _, s := range stated {
		values[s.Key] = s.Value
	}
	sizing := buildCanvasSizing(values)
	if sizing == nil || have == nil {
		return cmp.Or(sizing, have)
	}
	// Every field that is not known is left out of the JSON, so this lays what the resource states over the note.
	arguments, _ := json.Marshal(have)
	_ = json.Unmarshal(arguments, sizing)
	return sizing
}
