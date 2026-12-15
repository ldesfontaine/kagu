package verb

import (
	"errors"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
)

// Une lecture dit si elle est ouverte aux jetons, et une lecture fermée dit
// pourquoi ; une case ne se pose que sur une lecture ouverte.
func TestRegisterRead_ClosedSaysWhyAndCarriesNoBox(t *testing.T) {
	for name, tc := range map[string]struct {
		reading Reading
		want    error
	}{
		"open":                  {Reading{ID: "thing.read", Route: "GET /api/things", Token: true, OwnText: true, Filter: FilterNone}, nil},
		"closed with a reason":  {Reading{ID: "thing.read", Route: "GET /api/things", Reason: "r"}, nil},
		"read by a POST":        {Reading{ID: "thing.check", Route: "POST /api/things/check", Reason: "r"}, nil},
		"closed without reason": {Reading{ID: "thing.read", Route: "GET /api/things"}, ErrReadReason},
		"open with a reason":    {Reading{ID: "thing.read", Route: "GET /api/things", Token: true, Reason: "r", OwnText: true, Filter: FilterNone}, ErrReadReason},
		"box on a closed read":  {Reading{ID: "thing.read", Route: "GET /api/things", Reason: "r", Box: true, Label: "l", Summary: "s"}, ErrReadBoxClosed},
		"a write":               {Reading{ID: "thing.read", Route: "DELETE /api/things", Token: true, OwnText: true, Filter: FilterNone}, ErrReadRouteInvalid},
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
	if err := registry.RegisterRead(Reading{ID: "thing.read", Route: v.Route, Token: true, OwnText: true, Filter: FilterNone}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(v); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("got %v, want ErrDuplicate", err)
	}
}

// R-A4-15, R-A4-17 : une lecture ouverte aux jetons ne s'inscrit pas sans la
// liste de ses champs de tiers (ou sans dire que tout son texte est de Kagu)
// ni sans son filtre de portée ; une lecture fermée ne porte ni l'une ni
// l'autre.
func TestR_A4_15_ARegistryReadingOpenToTokensListsItsThirdPartyFields(t *testing.T) {
	names := []ThirdPartyField{{Path: "[].name", Source: untrusted.ContainerName}}
	for name, tc := range map[string]struct {
		reading Reading
		want    error
	}{
		"fields and a filter":    {Reading{ThirdParty: names, Filter: FilterMachine, Rows: []Rows{{Path: "[]", Machine: "machine_id"}}}, nil},
		"own text and no scope":  {Reading{OwnText: true, Filter: FilterNone}, nil},
		"no list at all":         {Reading{Filter: FilterNone}, ErrReadFields},
		"a list and own text":    {Reading{ThirdParty: names, OwnText: true, Filter: FilterNone}, ErrReadFields},
		"an unknown source":      {Reading{ThirdParty: []ThirdPartyField{{Path: "name", Source: "elsewhere"}}, Filter: FilterNone}, ErrReadField},
		"a field without a path": {Reading{ThirdParty: []ThirdPartyField{{Source: untrusted.HostName}}, Filter: FilterNone}, ErrReadField},
	} {
		reading := tc.reading
		reading.ID, reading.Route, reading.Token = "thing.read", "GET /api/things", true
		if err := (&Registry{}).RegisterRead(reading); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
	}
	closed := Reading{ID: "thing.read", Route: "GET /api/things", Reason: "r", ThirdParty: names}
	if err := (&Registry{}).RegisterRead(closed); !errors.Is(err, ErrReadFields) {
		t.Errorf("a closed reading with a list: got %v, want ErrReadFields", err)
	}
}

func TestR_A4_17_ARegistryReadingOpenToTokensNamesItsScopeFilter(t *testing.T) {
	for name, tc := range map[string]struct {
		reading Reading
		want    error
	}{
		"environment with rows": {Reading{Filter: FilterEnvironment, Rows: []Rows{{Path: "services[]", Service: "id"}}}, nil},
		"machine with rows":     {Reading{Filter: FilterMachine, Rows: []Rows{{Machine: "machine_id"}}}, nil},
		"none without rows":     {Reading{Filter: FilterNone}, nil},
		"no filter":             {Reading{}, ErrReadFilter},
		"an unknown filter":     {Reading{Filter: "everywhere"}, ErrReadFilter},
		"a filter judging none": {Reading{Filter: FilterEnvironment}, ErrReadFilter},
		"none judging rows":     {Reading{Filter: FilterNone, Rows: []Rows{{Machine: "machine_id"}}}, ErrReadFilter},
	} {
		reading := tc.reading
		reading.ID, reading.Route, reading.Token, reading.OwnText = "thing.read", "GET /api/things", true, true
		if err := (&Registry{}).RegisterRead(reading); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
	}
}
