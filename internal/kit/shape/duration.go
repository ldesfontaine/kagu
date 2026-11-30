package shape

import (
	"strconv"
	"time"
)

// FormatDuration écrit une durée comme time.ParseDuration la relit, dans une
// seule unité, la plus grande qui tombe juste : « 2h », « 5m », « 90s » ;
// zéro s'écrit « 0s ». Le manifeste et `kagu grant --for` l'écrivent ainsi.
func FormatDuration(value time.Duration) string {
	switch {
	case value == 0:
		return "0s"
	case value%time.Hour == 0:
		return strconv.FormatInt(int64(value/time.Hour), 10) + "h"
	case value%time.Minute == 0:
		return strconv.FormatInt(int64(value/time.Minute), 10) + "m"
	case value%time.Second == 0:
		return strconv.FormatInt(int64(value/time.Second), 10) + "s"
	}
	return value.String()
}
