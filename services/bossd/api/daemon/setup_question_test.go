package server

import (
	"testing"

	"github.com/recurser/bossd/internal/setupcheck"
)

func TestSetupQuestionFlag(t *testing.T) {
	for _, required := range []bool{false, true} {
		got := setupCheckResultToProto(setupcheck.Result{ID: "repo-trusted", IsAnswerRequired: required})
		if got.GetIsAnswerRequired() != required {
			t.Fatalf("answer flag = %v, want %v", got.GetIsAnswerRequired(), required)
		}
	}
}
