package verb

import (
	"slices"
	"testing"
)

// service.release.label (D2 §5, « Verbes ») : niveau 1, son propre inverse
// (avec l'ancien nom), un service visé par {id}, la version par {number},
// jamais par son nom ; le corps ne porte que le nom. N'envoie aucun ordre.
func TestDefault_ServiceReleaseLabelIsLevelOneAndItsOwnReverse(t *testing.T) {
	label, ok := Default.Lookup("service.release.label")
	if !ok {
		t.Fatal("service.release.label is not registered")
	}
	if label.Route != "PUT /api/directory/services/{id}/releases/{number}/label" {
		t.Errorf("route %q", label.Route)
	}
	if label.Level != 1 || label.Reverse != label.ID || label.Target != TargetService {
		t.Errorf("service.release.label : %+v", label)
	}
	if !slices.Equal(label.Params, []string{"id", "number"}) || !slices.Equal(label.Body, []string{"label"}) {
		t.Errorf("params %v, body %v", label.Params, label.Body)
	}
	if label.Order != "" || label.Right != "" || label.Audit == "" {
		t.Errorf("order %q, right %q, audit %q: want no order, an audit action", label.Order, label.Right, label.Audit)
	}
}

// service.release.label est fermé aux jetons tant que release_label n'est pas
// une source marquée d'untrusted lue par GET …/releases (R-A4-15, T11-13) :
// un nom écrit par un jeton serait relu par les jetons sans marque.
func TestDefault_ServiceReleaseLabelStaysClosedToTokens(t *testing.T) {
	label, ok := Default.Lookup("service.release.label")
	if !ok {
		t.Fatal("service.release.label is not registered")
	}
	if label.Token {
		t.Error("service.release.label is open to tokens")
	}
}
