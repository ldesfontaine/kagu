package secretdraw

import (
	"regexp"
	"testing"
)

func TestDraw_EachShapeHoldsItsLengthAndAlphabet(t *testing.T) {
	alphabets := map[string]*regexp.Regexp{
		Password:  regexp.MustCompile(`^[A-Za-z0-9]+$`),
		Hex:       regexp.MustCompile(`^[0-9a-f]+$`),
		Base64URL: regexp.MustCompile(`^[A-Za-z0-9_-]+$`),
	}
	for generator, alphabet := range alphabets {
		for _, length := range []int{MinLength, 17, 43, 63, MaxLength} {
			value, err := Draw(generator, length)
			if err != nil || len(value) != length || !alphabet.MatchString(value) {
				t.Errorf("%s(%d) = %q, %v", generator, length, value, err)
			}
		}
	}
}

func TestDraw_NoDrawRepeats(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		value, err := Draw(Password, MinLength)
		if err != nil || seen[value] {
			t.Fatalf("%q twice or failed: %v", value, err)
		}
		seen[value] = true
	}
}

func TestDraw_RefusesWhatItDoesNotKnow(t *testing.T) {
	for name, call := range map[string]func() (string, error){
		"unknown generator": func() (string, error) { return Draw("uuid", 32) },
		"empty generator":   func() (string, error) { return Draw("", 32) },
		"too short":         func() (string, error) { return Draw(Hex, MinLength-1) },
		"too long":          func() (string, error) { return Draw(Hex, MaxLength+1) },
		"negative":          func() (string, error) { return Draw(Password, -1) },
	} {
		if value, err := call(); err == nil || value != "" {
			t.Errorf("%s: %q, %v", name, value, err)
		}
	}
}

// Le tirage par rejet n'a pas de biais de modulo : chaque lettre revient à peu
// près aussi souvent (60 160 tirages, 62 lettres : ~970 chacune).
func TestDraw_PasswordLettersAreUniform(t *testing.T) {
	counts := map[rune]int{}
	for range 470 {
		value, err := Draw(Password, MaxLength)
		if err != nil {
			t.Fatal(err)
		}
		for _, letter := range value {
			counts[letter]++
		}
	}
	if len(counts) != len(passwordAlphabet) {
		t.Fatalf("%d letters seen of %d", len(counts), len(passwordAlphabet))
	}
	for letter, count := range counts {
		if count < 750 || count > 1200 {
			t.Errorf("%c came %d times", letter, count)
		}
	}
}
