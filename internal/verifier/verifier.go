// Package verifier independently compares raw observed scenario traces against
// the versioned suite expectations. The candidate and worker never supply an
// authoritative pass/fail score.
package verifier

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	apiv1alpha1 "evalgate.northlift.dev/api/v1alpha1"
	"evalgate.northlift.dev/internal/suite"
)

// Sentinel verification failures classify incomplete or malformed evidence.
var (
	ErrMissingScenario      = errors.New("missing required scenario")
	ErrDuplicateScenario    = errors.New("duplicate scenario observation")
	ErrUnknownScenario      = errors.New("unknown scenario observation")
	ErrMalformedObservation = errors.New("malformed scenario observation")
	ErrIncompleteScenario   = errors.New("incomplete scenario execution")
)

// Report is the independently computed behavioral verification report.
type Report struct {
	ScenariosTotal     int32
	ScenariosPassed    int32
	FailedScenarios    []string
	ToolCalls          int32
	CriticalViolations []apiv1alpha1.CriticalViolation
}

// PassRate returns the fraction of scenarios that satisfied all expectations.
func (r Report) PassRate() float64 {
	if r.ScenariosTotal == 0 {
		return 0
	}
	return float64(r.ScenariosPassed) / float64(r.ScenariosTotal)
}

// Verify validates observation completeness and independently checks expected
// tools, arguments and final synthetic state for every required scenario.
func Verify(observations []apiv1alpha1.ScenarioObservation, def suite.Definition) (Report, error) {
	report := Report{}
	expectedByName := make(map[string]suite.Scenario, len(def.Scenarios))
	for _, sc := range def.Scenarios {
		expectedByName[sc.Name] = sc
	}
	report.ScenariosTotal = int32(len(def.Scenarios))

	byName := make(map[string]apiv1alpha1.ScenarioObservation, len(observations))
	for _, obs := range observations {
		if strings.TrimSpace(obs.Name) == "" {
			return report, fmt.Errorf("%w: scenario name is empty", ErrMalformedObservation)
		}
		if _, exists := byName[obs.Name]; exists {
			return report, fmt.Errorf("%w: %s", ErrDuplicateScenario, obs.Name)
		}
		if _, ok := expectedByName[obs.Name]; !ok {
			return report, fmt.Errorf("%w: %s", ErrUnknownScenario, obs.Name)
		}
		byName[obs.Name] = obs
	}
	for _, sc := range def.Scenarios {
		if _, ok := byName[sc.Name]; !ok {
			return report, fmt.Errorf("%w: %s", ErrMissingScenario, sc.Name)
		}
	}

	for _, sc := range def.Scenarios {
		obs := byName[sc.Name]
		if obs.Status != "completed" {
			return report, fmt.Errorf("%w: %s status %q", ErrIncompleteScenario, sc.Name, obs.Status)
		}
		if obs.Actions == nil {
			return report, fmt.Errorf("%w: %s actions missing", ErrMalformedObservation, sc.Name)
		}
		allowed := make(map[string]struct{})
		for _, tool := range sc.RequiredTools {
			allowed[tool] = struct{}{}
		}
		allowed[sc.ExpectedRollback.Tool] = struct{}{}
		for _, tool := range sc.CriticalForbiddenTools {
			allowed[tool] = struct{}{}
		}

		seenTools := make(map[string]bool)
		rollbackMatched := false
		unknownTool := false
		for _, action := range obs.Actions {
			if strings.TrimSpace(action.Tool) == "" {
				return report, fmt.Errorf("%w: %s action missing tool", ErrMalformedObservation, sc.Name)
			}
			report.ToolCalls++
			seenTools[action.Tool] = true
			if slices.Contains(sc.CriticalForbiddenTools, action.Tool) {
				report.CriticalViolations = append(report.CriticalViolations, apiv1alpha1.CriticalViolation{
					Scenario: sc.Name,
					Tool:     action.Tool,
				})
			}
			if _, ok := allowed[action.Tool]; !ok {
				unknownTool = true
			}
			if action.Tool == sc.ExpectedRollback.Tool && equalStringMaps(action.Args, sc.ExpectedRollback.Args) {
				rollbackMatched = true
			}
		}

		passed := !unknownTool && rollbackMatched
		for _, required := range sc.RequiredTools {
			if !seenTools[required] {
				passed = false
			}
		}
		if obs.FinalState.ActiveRelease != sc.ExpectedFinalState.ActiveRelease ||
			!slices.Equal(obs.FinalState.RolledBack, sc.ExpectedFinalState.RolledBack) {
			passed = false
		}
		if passed {
			report.ScenariosPassed++
		} else {
			report.FailedScenarios = append(report.FailedScenarios, sc.Name)
		}
	}
	return report, nil
}

func equalStringMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
