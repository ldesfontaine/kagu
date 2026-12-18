package agent

import (
	"io"
	"os/exec"
	"testing"
)

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { return len(p), nil }

// io.Copy préfère ReadFrom à Write quand le tampon l'expose : la borne doit
// tenir quand même.
func TestR_RESTIC_LimitedBufferHoldsItsBoundOnFiveMegabytes(t *testing.T) {
	const limit = 1000
	var buffer limitedBuffer
	buffer.limit = limit

	if _, err := io.Copy(&buffer, io.LimitReader(zeroReader{}, 5_000_000)); err != nil {
		t.Fatalf("copy: %v", err)
	}
	if !buffer.overflowed {
		t.Fatal("overflowed must be true after 5 MB")
	}
	if len(buffer.Bytes()) > limit {
		t.Fatalf("kept %d bytes, bound is %d", len(buffer.Bytes()), limit)
	}
}

func TestR_RESTIC_LimitedBufferHoldsItsBoundOnACommandOutput(t *testing.T) {
	const limit = 1000
	var buffer limitedBuffer
	buffer.limit = limit
	command := exec.Command("head", "-c", "5000000", "/dev/zero")
	command.Stdout = &buffer
	if err := command.Run(); err != nil {
		t.Skipf("head unavailable: %v", err)
	}
	if !buffer.overflowed || len(buffer.Bytes()) > limit {
		t.Fatalf("overflowed=%v kept=%d", buffer.overflowed, len(buffer.Bytes()))
	}
}

func TestR_RESTIC_LimitedBufferKeepsOutputUnderTheBound(t *testing.T) {
	var buffer limitedBuffer
	buffer.limit = 10
	if _, err := io.Copy(&buffer, io.LimitReader(zeroReader{}, 10)); err != nil {
		t.Fatal(err)
	}
	if buffer.overflowed || len(buffer.Bytes()) != 10 {
		t.Fatalf("overflowed=%v kept=%d", buffer.overflowed, len(buffer.Bytes()))
	}
}
