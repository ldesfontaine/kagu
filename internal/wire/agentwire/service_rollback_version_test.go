package agentwire

import "testing"

// PREP T06-32 : l'agent qui remet aussi conf/ le dit en annonçant le numéro 2
// (en-tête HeaderAgentServiceRollback, lu par machine.CanRollBackService).
func TestR_D4_6_TheServiceRollbackVersionSaysConfComesBack(t *testing.T) {
	if ServiceRollbackVersion != 2 {
		t.Fatalf("ServiceRollbackVersion = %d, want 2 (conf/ remis avec compose.yml et .env)", ServiceRollbackVersion)
	}
}
