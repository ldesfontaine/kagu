package verb

import (
	"errors"
	"testing"
)

// Une lecture dit si elle est ouverte aux jetons, et une lecture fermée dit
// pourquoi ; une case ne se pose que sur une lecture ouverte.
func TestRegisterRead_ClosedSaysWhyAndCarriesNoBox(t *testing.T) {
	for name, tc := range map[string]struct {
		reading Reading
		want    error
	}{
		"open":                  {Reading{ID: "thing.read", Route: "GET /api/things", Token: true}, nil},
		"closed with a reason":  {Reading{ID: "thing.read", Route: "GET /api/things", Reason: "r"}, nil},
		"read by a POST":        {Reading{ID: "thing.check", Route: "POST /api/things/check", Reason: "r"}, nil},
		"closed without reason": {Reading{ID: "thing.read", Route: "GET /api/things"}, ErrReadReason},
		"open with a reason":    {Reading{ID: "thing.read", Route: "GET /api/things", Token: true, Reason: "r"}, ErrReadReason},
		"box on a closed read":  {Reading{ID: "thing.read", Route: "GET /api/things", Reason: "r", Box: true, Label: "l", Summary: "s"}, ErrReadBoxClosed},
		"a write":               {Reading{ID: "thing.read", Route: "DELETE /api/things", Token: true}, ErrReadRouteInvalid},
	} {
		if err := (&Registry{}).RegisterRead(tc.reading); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
	}
}

// Une route servie n'a qu'un seul registre : un verbe ne reprend pas celle
// d'une lecture, comme RegisterRead refuse celle d'un verbe.
func TestRegister_RefusesTheRouteOfAReading(t *testing.T) {
	v := valid()
	registry := &Registry{}
	if err := registry.RegisterRead(Reading{ID: "thing.read", Route: v.Route, Token: true}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(v); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("got %v, want ErrDuplicate", err)
	}
}
