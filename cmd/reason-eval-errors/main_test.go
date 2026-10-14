package main

import "testing"

func TestGrounded_NeedsATermFromEveryGroup(t *testing.T) {
	if !grounded("The Elastic IP allocation does not exist.", [][]string{{"allocation", "eip"}}) {
		t.Error("a reply naming the cause was not grounded")
	}
	if grounded("Something went wrong with the network.", [][]string{{"allocation", "eip"}}) {
		t.Error("a vague reply counted as grounded")
	}
	if !grounded("anything", nil) {
		t.Error("no expectation should not fail grounding")
	}
	if grounded("allocation only", [][]string{{"allocation"}, {"snapshot"}}) {
		t.Error("every group must be hit")
	}
}
