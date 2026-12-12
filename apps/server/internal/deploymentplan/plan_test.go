package deploymentplan

import "testing"

func TestNormalizeUsesFixedRuntimePolicies(t *testing.T) {
	tests := []struct {
		name       string
		suggestion Suggestion
		minutes    int
		display    int
		cpu        int
		memory     int
		access     string
		runtime    string
	}{
		{name: "easy shared", suggestion: Suggestion{Difficulty: "easy", AccessMode: "shared"}, minutes: 39, display: 39, cpu: 1, memory: 128, access: AccessShared, runtime: RuntimeStaticHTML},
		{name: "medium private dynamic", suggestion: Suggestion{Difficulty: "medium", AccessMode: "private", RuntimeTemplate: RuntimeBasicWeb}, minutes: 59, display: 59, cpu: 2, memory: 256, access: AccessPrivate, runtime: RuntimeBasicWeb},
		{name: "hard bounded", suggestion: Suggestion{Difficulty: "hard", AccessMode: "something-unsafe", RuntimeTemplate: "arbitrary_image"}, minutes: 89, display: 89, cpu: 5, memory: 512, access: AccessPrivate, runtime: RuntimeStaticHTML},
		{name: "unknown safe defaults", suggestion: Suggestion{Difficulty: "unknown", AccessMode: "unknown"}, minutes: 39, display: 39, cpu: 1, memory: 128, access: AccessPrivate, runtime: RuntimeStaticHTML},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			plan := Normalize(test.suggestion)
			if plan.RuntimeDurationMinutes != test.minutes || plan.DisplayDurationMinutes != test.display || plan.CPUDeciCores != test.cpu || plan.MemoryMB != test.memory || plan.AccessMode != test.access || plan.RuntimeTemplate != test.runtime {
				t.Fatalf("unexpected plan: %#v", plan)
			}
			if plan.Deployable || plan.ImageStatus != ImagePending {
				t.Fatalf("image phase must stay pending: %#v", plan)
			}
		})
	}
}
