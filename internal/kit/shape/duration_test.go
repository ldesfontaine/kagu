package shape

import (
	"testing"
	"time"
)

func TestFormatDuration_WritesOneUnitThatParsesBack(t *testing.T) {
	cases := map[time.Duration]string{
		0:                          "0s",
		2 * time.Hour:              "2h",
		24 * time.Hour:             "24h",
		5 * time.Minute:            "5m",
		90 * time.Second:           "90s",
		1500 * time.Millisecond:    "1.5s",
		time.Hour + 30*time.Minute: "90m",
	}
	for value, want := range cases {
		got := FormatDuration(value)
		if got != want {
			t.Errorf("FormatDuration(%v) = %q, attendu %q", value, got, want)
		}
		if parsed, err := time.ParseDuration(got); err != nil || parsed != value {
			t.Errorf("%q ne se relit pas en %v : %v, %v", got, value, parsed, err)
		}
	}
}
