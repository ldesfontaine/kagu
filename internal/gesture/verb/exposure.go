package verb

import "github.com/ldesfontaine/kagu/internal/kit/audit"

// Les gestes de l'exposition (E2) sont de niveau 3 : ils font taire une
// alerte de sécurité. Aucun jeton n'y va : un agent IA trompé ferait taire
// l'alerte du port qu'on vient de lui faire ouvrir. Il lit l'exposition
// (GET /api/machines/{id}/exposure), jamais ne marque ni ne reconnaît. « Tout
// marquer attendu » est ces gestes en une fois : inscrit lui aussi, même
// niveau, car la garde R-A4-1 veut un classement pour chaque route d'écriture.
// Son Audit nomme l'action des ports (expected_port.create) ; le geste écrit
// aussi known_ssh_key.create pour chaque clé qu'il reconnaît : le registre
// ne porte qu'une action par verbe.
func init() {
	const reason = "api_token.verb_exposure_reason"
	Default.MustRegister(Verb{
		ID: "exposure.port.expect", Route: "PUT /api/machines/{id}/expected-ports/{proto}/{port}",
		Params: []string{"id", "proto", "port"}, Body: []string{"note"}, Target: TargetMachine,
		Label: "api_token.verb_exposure_port_expect", Summary: "api_token.verb_exposure_port_expect_text",
		Level: 3, Reason: reason, Audit: audit.ExpectedPortCreate,
	})
	Default.MustRegister(Verb{
		ID: "exposure.port.unexpect", Route: "DELETE /api/machines/{id}/expected-ports/{proto}/{port}",
		Params: []string{"id", "proto", "port"}, Body: []string{}, Target: TargetMachine,
		Label: "api_token.verb_exposure_port_unexpect", Summary: "api_token.verb_exposure_port_unexpect_text",
		Level: 3, Reason: reason, Audit: audit.ExpectedPortDelete,
	})
	// Une clé se reconnaît sur toutes les machines : aucun objet visé.
	Default.MustRegister(Verb{
		ID: "exposure.key.recognise", Route: "PUT /api/ssh-keys/known/{fingerprint}",
		Params: []string{"fingerprint"}, Body: []string{"label"}, Target: TargetNone,
		Label: "api_token.verb_exposure_key_recognise", Summary: "api_token.verb_exposure_key_recognise_text",
		Level: 3, Reason: reason, Audit: audit.KnownSSHKeyCreate,
	})
	Default.MustRegister(Verb{
		ID: "exposure.key.unrecognise", Route: "DELETE /api/ssh-keys/known/{fingerprint}",
		Params: []string{"fingerprint"}, Body: []string{}, Target: TargetNone,
		Label: "api_token.verb_exposure_key_unrecognise", Summary: "api_token.verb_exposure_key_unrecognise_text",
		Level: 3, Reason: reason, Audit: audit.KnownSSHKeyDelete,
	})
	Default.MustRegister(Verb{
		ID: "exposure.accept_all", Route: "POST /api/machines/{id}/exposure/accept-all",
		Params: []string{"id"}, Body: []string{"note", "ports", "fingerprints"}, Target: TargetMachine,
		Label: "api_token.verb_exposure_accept_all", Summary: "api_token.verb_exposure_accept_all_text",
		Level: 3, Reason: reason, Audit: audit.ExpectedPortCreate,
	})
}
