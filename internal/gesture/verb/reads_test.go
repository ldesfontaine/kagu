package verb

import "testing"

// Le plan de copie porte des champs venus d'ailleurs sans liste : sa lecture
// est fermée pour cette raison, alors que le geste de copie reste ouvert.
func TestR_A4_15_TheCopyPlanIsClosedForItsUnmarkedFields(t *testing.T) {
	reading, found := Default.LookupRead("environment.copy_plan.read")
	if !found {
		t.Fatal("environment.copy_plan.read is not registered")
	}
	if reading.Token {
		t.Error("the copy plan read must be closed to tokens")
	}
	if want := "api_token.read_reason_unlisted"; reading.Reason != want {
		t.Errorf("reason = %q, want %q", reading.Reason, want)
	}
	gesture, found := Default.Lookup(CopyEnvironment)
	if !found {
		t.Fatal("environment.copy is not registered")
	}
	if !gesture.Token || gesture.Level != 1 {
		t.Errorf("environment.copy: token=%v level=%d, want open at level 1", gesture.Token, gesture.Level)
	}
}
