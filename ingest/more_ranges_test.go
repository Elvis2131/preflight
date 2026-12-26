package ingest

import (
	"testing"

	"preflight/core"
)

// Terraform can give a VPC a second range in a resource of its own, or inside a module. Then a subnet outside the first one
// is not remarkable.
func TestMoreRanges_WhatMayAddOne(t *testing.T) {
	const vpc = `resource "aws_vpc" "v" { cidr_block = "10.0.0.0/16" }` + "\n"
	for name, c := range map[string]struct {
		src  string
		want bool
	}{
		"nothing": {vpc, false},
		"a second range": {vpc + `resource "aws_vpc_ipv4_cidr_block_association" "b" {
  vpc_id = aws_vpc.v.id
  cidr_block = "10.9.0.0/16"
}`, true},
		"a second range of another VPC": {vpc + `resource "aws_vpc_ipv4_cidr_block_association" "b" {
  vpc_id = aws_vpc.main.id
  cidr_block = "10.9.0.0/16"
}`, false},
		"a second range of a VPC that cannot be read": {vpc + `resource "aws_vpc_ipv4_cidr_block_association" "b" {
  vpc_id = var.vpc
  cidr_block = "10.9.0.0/16"
}`, true},
		"a module that gets the VPC": {vpc + `module "network" {
  source = "./network"
  vpc_id = aws_vpc.v.id
}`, true},
		"a module that does not": {vpc + `module "network" {
  source = "./network"
}`, false},
		"a claim under our own name": {`resource "aws_vpc" "v" {
  cidr_block = "10.0.0.0/16"
  more_address_ranges = "yes"
}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			n := ingestNode(t, "aws_vpc.v", map[string]string{"r.tf": c.src})
			if _, got := n.RawAttributes[core.MoreRangesAttr]; got != c.want {
				t.Errorf("more ranges = %v, want %v", n.RawAttributes[core.MoreRangesAttr], c.want)
			}
		})
	}
}

// Nor can a drawing hide the question with a key of ours.
func TestMoreRanges_NotFromADrawing(t *testing.T) {
	res, err := IngestCanvas(core.CanvasDocument{Nodes: []core.CanvasNode{
		{ID: "vpc", Type: core.NodeTypeNetworkBoundary, ServiceID: "aws_vpc", CIDRBlock: "10.0.0.0/16", Capability: map[string]string{core.MoreRangesAttr: "yes"}},
		{ID: "db", Type: core.NodeTypeManagedDatabase}, {ID: "entry", Type: core.NodeTypeDNS},
	}}, awsRegistry(t), 1)
	if err != nil || res.IR == nil {
		t.Fatalf("%v %+v", err, res.Insufficient)
	}
	for _, n := range res.IR.Nodes {
		if n.RawAttributes[core.MoreRangesAttr] != nil {
			t.Errorf("%s: %v, want nothing", n.ID, n.RawAttributes[core.MoreRangesAttr])
		}
	}
}
