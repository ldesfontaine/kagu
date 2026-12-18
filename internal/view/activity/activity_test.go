package activity

import (
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/view/attention"
)

func TestTouchedObject(t *testing.T) {
	for name, tc := range map[string]struct {
		event audit.Event
		want  string
	}{
		"a machine gesture":   {audit.Event{ObjectKind: audit.ObjectMachine, ObjectID: "m1"}, "/api/machines/m1/diagnosis"},
		"a service gesture":   {audit.Event{ObjectKind: audit.ObjectService, ObjectID: "s1"}, "/api/services/s1/diagnosis"},
		"an out of scope":     {audit.Event{Action: audit.APITokenDeny, ObjectKind: audit.ObjectAPIToken, Details: audit.Details{"verb": "probe.pause", "machine": "m2"}}, "/api/machines/m2/diagnosis"},
		"a service request":   {audit.Event{Action: audit.VerbRequest, ObjectKind: audit.ObjectVerb, Details: audit.Details{"verb": "service.remove", "object_id": "s3"}}, "/api/services/s3/diagnosis"},
		"a request, no id":    {audit.Event{Action: audit.VerbRequest, ObjectKind: audit.ObjectVerb, Details: audit.Details{"verb": "service.remove"}}, ""},
		"a probe":             {audit.Event{ObjectKind: audit.ObjectProbe, ObjectID: "p1"}, ""},
		"an unknown verb":     {audit.Event{Action: audit.APITokenDeny, Details: audit.Details{"verb": "ghost", "object_id": "x"}}, ""},
		"no machine, no kind": {audit.Event{Action: audit.APITokenDeny}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			objectType, objectID := touchedObject(tc.event)
			if got := attention.DiagnosisAddress(objectType, objectID); got != tc.want {
				t.Errorf("dossier = %q, want %q", got, tc.want)
			}
		})
	}
}
