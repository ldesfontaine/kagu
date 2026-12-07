package testkit

import "testing"

// fakeTB note le sort que SkipOutsideCI donne au test.
type fakeTB struct {
	testing.TB
	failed  string
	skipped string
}

func (f *fakeTB) Helper()           {}
func (f *fakeTB) Fatal(args ...any) { f.failed = args[0].(string) }
func (f *fakeTB) Skip(args ...any)  { f.skipped = args[0].(string) }

func TestSkipOutsideCI_FailsInCISkipsElsewhere(t *testing.T) {
	cases := []struct {
		name, ci           string
		wantFail, wantSkip string
	}{
		{"CI set", "true", "ci reason", ""},
		{"CI empty", "", "", "local reason"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("CI", c.ci)
			fake := &fakeTB{}
			SkipOutsideCI(fake, "ci reason", "local reason")
			if fake.failed != c.wantFail || fake.skipped != c.wantSkip {
				t.Errorf("failed=%q skipped=%q, want %q and %q", fake.failed, fake.skipped, c.wantFail, c.wantSkip)
			}
		})
	}
}
