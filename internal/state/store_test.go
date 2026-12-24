package state

import "testing"

func TestLifecycle(testingContext *testing.T) {
	agent := Agent{Phase: "ready"}
	for _, phase := range []string{"accepted", "working", "blocked", "working", "completed"} {
		if err := agent.Transition(phase, "details"); err != nil {
			testingContext.Fatal(err)
		}
	}
	if agent.Transition("working", "") == nil || agent.Result != "details" {
		testingContext.Fatal("lost terminal result")
	}
}
