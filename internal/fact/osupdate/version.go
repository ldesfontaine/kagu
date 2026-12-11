package osupdate

import "strings"

// CompareVersions ordonne deux versions comme dpkg : l'époque, puis la version
// amont, puis la révision. Il rend un nombre négatif, nul ou positif.
func CompareVersions(a, b string) int {
	epochA, restA := splitEpoch(a)
	epochB, restB := splitEpoch(b)
	if c := compareParts(epochA, epochB); c != 0 {
		return c
	}
	upstreamA, revisionA := splitRevision(restA)
	upstreamB, revisionB := splitRevision(restB)
	if c := compareParts(upstreamA, upstreamB); c != 0 {
		return c
	}
	return compareParts(revisionA, revisionB)
}

func splitEpoch(version string) (epoch, rest string) {
	epoch, rest, found := strings.Cut(version, ":")
	if !found {
		return "0", version
	}
	return epoch, rest
}

// splitRevision coupe au dernier tiret : la révision est ce qui le suit.
func splitRevision(version string) (upstream, revision string) {
	if i := strings.LastIndexByte(version, '-'); i >= 0 {
		return version[:i], version[i+1:]
	}
	return version, ""
}

// compareParts compare par alternance : une suite de signes qui ne sont pas
// des chiffres, puis une suite de chiffres, et ainsi de suite.
func compareParts(a, b string) int {
	for a != "" || b != "" {
		var lettersA, lettersB string
		lettersA, a = takeWhile(a, isNotDigit)
		lettersB, b = takeWhile(b, isNotDigit)
		if c := compareLetters(lettersA, lettersB); c != 0 {
			return c
		}
		var digitsA, digitsB string
		digitsA, a = takeWhile(a, isDigit)
		digitsB, b = takeWhile(b, isDigit)
		if c := compareNumbers(digitsA, digitsB); c != 0 {
			return c
		}
	}
	return 0
}

func takeWhile(text string, keep func(byte) bool) (taken, rest string) {
	end := 0
	for end < len(text) && keep(text[end]) {
		end++
	}
	return text[:end], text[end:]
}

func isDigit(c byte) bool    { return c >= '0' && c <= '9' }
func isNotDigit(c byte) bool { return !isDigit(c) }

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// letterWeight : le tilde passe avant tout, même avant la fin du texte ; les
// lettres avant les autres signes.
func letterWeight(c byte) int {
	switch {
	case c == '~':
		return -1
	case isLetter(c):
		return int(c)
	default:
		return int(c) + 256
	}
}

func compareLetters(a, b string) int {
	for i := 0; i < len(a) || i < len(b); i++ {
		var weightA, weightB int
		if i < len(a) {
			weightA = letterWeight(a[i])
		}
		if i < len(b) {
			weightB = letterWeight(b[i])
		}
		if weightA != weightB {
			return weightA - weightB
		}
	}
	return 0
}

func compareNumbers(a, b string) int {
	a = strings.TrimLeft(a, "0")
	b = strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	return strings.Compare(a, b)
}
