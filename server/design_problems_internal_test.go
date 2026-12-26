package server

import (
	"sync/atomic"
	"testing"

	"preflight/core"
)

// The repairs of a design are tried beside each other. When a try breaks, the one who asked is told, as with any other
// request, and the program goes on.
func TestProblemFinder_ABrokenTryIsToldToTheCaller(t *testing.T) {
	finder, err := problemFinder()
	if err != nil {
		t.Fatal(err)
	}
	net, err := StarterNetworkOf(core.StarterNetwork{Region: "eu-west-1", Range: "10.0.0.0/12", Zones: 2})
	if err != nil {
		t.Fatal(err)
	}
	doc := net.Canvas
	for _, id := range []string{"a", "b", "c"} {
		doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: id, Label: id, Type: core.NodeTypeCompute, ServiceID: "aws_instance", Capability: map[string]string{}})
		doc.Edges = append(doc.Edges, core.CanvasEdge{ID: "in " + id, Type: core.EdgeTypeContainedIn, From: id, To: "vpc"})
	}
	read := finder.Read
	breakAt := func(n int64) (reads int64, told any) {
		var count atomic.Int64
		finder.Read = func(d core.CanvasDocument) *core.IR {
			if count.Add(1) == n {
				panic("a try broke")
			}
			return read(d)
		}
		defer func() { reads, told = count.Load(), recover() }()
		if problems, _ := finder.Find(doc, core.Workload{Regions: []string{"eu-west-1"}}); len(problems) == 0 {
			t.Fatal("nothing is wrong with the design, so nothing was tried")
		}
		return
	}
	all, told := breakAt(-1)
	if told != nil {
		t.Fatal(told)
	}
	for n := range all {
		if _, told := breakAt(n + 1); told != "a try broke" {
			t.Errorf("read %d of %d broke, and the caller was told %v", n+1, all, told)
		}
	}
}
