package shape

import (
	"math"
	"strconv"
	"testing"
)

func TestByteSize(t *testing.T) {
	cases := []struct {
		text string
		want int64
		ok   bool
	}{
		{"128M", 128 << 20, true},
		{"1G", 1 << 30, true},
		{"512K", 512 << 10, true},
		{"4096", 4096, true},
		{"", 0, false},
		{"0G", 0, false},
		{"-1G", 0, false},
		{"1.5G", 0, false},
		{"1 G", 0, false},
		{"1GB", 0, false},
		{"1g", 0, false},
		{"G", 0, false},
		{"1G2", 0, false},
		{"8589934592G", 0, false},
		{strconv.FormatInt(math.MaxInt64, 10), math.MaxInt64, true},
		{"99999999999999999999", 0, false},
	}
	for _, c := range cases {
		got, ok := ByteSize(c.text)
		if got != c.want || ok != c.ok {
			t.Errorf("ByteSize(%q) = %d, %v ; want %d, %v", c.text, got, ok, c.want, c.ok)
		}
	}
}
