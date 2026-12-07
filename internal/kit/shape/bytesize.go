package shape

import (
	"math"
	"strconv"
	"strings"
)

// ByteSize lit une taille écrite comme un modèle la donne (« 128M », « 1G »,
// « 512K », ou des octets seuls) : K, M et G sont des puissances de 1024, les
// Gio de l'écran. Faux pour tout autre texte, un zéro, ou une taille qui ne
// tient pas dans un int64.
func ByteSize(text string) (int64, bool) {
	digits, unit := strings.TrimRight(text, "KMG"), strings.TrimLeft(text, "0123456789")
	if digits == "" || len(unit) > 1 || strings.Trim(digits, "0123456789") != "" {
		return 0, false
	}
	count, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || count < 1 {
		return 0, false
	}
	factor := int64(1)
	switch unit {
	case "K":
		factor = 1 << 10
	case "M":
		factor = 1 << 20
	case "G":
		factor = 1 << 30
	}
	if count > math.MaxInt64/factor {
		return 0, false
	}
	return count * factor, true
}
