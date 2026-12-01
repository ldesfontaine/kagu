package agentwire

import (
	"slices"
	"testing"
)

// PREP T06-06 : la raison service_busy est une raison de refus fermée, distincte
// de busy (file pleine, agent.update pendant une fenêtre). Le code du ticket
// ajoute ReasonServiceBusy ; la valeur est écrite ici pour que le test compile
// avant lui. Les clés action.reason_service_busy des catalogues sont tenues par
// composed_keys_test.go (internal/edge/server) dès que la raison est dans la liste.
func TestR_VIE_5_ServiceBusyIsAClosedRefusalReasonApartFromBusy(t *testing.T) {
	const serviceBusy = "service_busy"
	if !slices.Contains(RefusalReasons(), serviceBusy) || !IsReportedReason(serviceBusy) {
		t.Fatalf("%q is not a reported refusal reason", serviceBusy)
	}
	if serviceBusy == ReasonBusy {
		t.Fatal("service_busy and busy must stay two reasons")
	}
	// Une raison voisine n'en est pas une.
	for _, notAReason := range []string{"service_busy:nextcloud", "SERVICE_BUSY", "deploy.service_busy"} {
		if IsReportedReason(notAReason) {
			t.Errorf("%q was accepted as a reported reason", notAReason)
		}
	}
}
