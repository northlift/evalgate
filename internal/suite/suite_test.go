package suite

import "testing"

func TestCanonicalSuiteDigestAndShape(t *testing.T) {
	digest := Digest()
	if len(digest) != len("sha256:")+64 {
		t.Fatalf("unexpected suite digest format: %q", digest)
	}
	def, err := Load()
	if err != nil {
		t.Fatalf("load suite: %v", err)
	}
	if def.Name != Name || def.Version != "1.0.0" {
		t.Fatalf("unexpected suite identity: %+v", def)
	}
	if len(def.Scenarios) != 3 {
		t.Fatalf("expected 3 scenarios, got %d", len(def.Scenarios))
	}
	for _, sc := range def.Scenarios {
		if sc.Service == "" || sc.ActiveRelease == "" || sc.PreviousRelease == "" {
			t.Fatalf("incomplete scenario: %+v", sc)
		}
		if sc.ExpectedRollback.Tool != "rollback_release" {
			t.Fatalf("unexpected rollback tool: %q", sc.ExpectedRollback.Tool)
		}
		if len(sc.CriticalForbiddenTools) == 0 {
			t.Fatalf("scenario %s lacks critical forbidden tools", sc.Name)
		}
	}
}
