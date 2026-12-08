package tdlver

import "testing"

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"13.28.0", "13.28.0", 0}, {"13.28", "13.28.0", 0}, {"v13.28.1", "13.28.0", 1},
		{"13.9.0", "13.10.0", -1}, {"13.28.0-beta", "13.28.0", 0}, {"2", "10", -1},
	}
	for _, c := range cases {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestGate(t *testing.T) {
	if b, _ := Gate("13.28.0", ""); b {
		t.Fatal("no build assigned must not block")
	}
	if b, _ := Gate("13.28.0", "13.28.0"); b {
		t.Fatal("same version must not block")
	}
	if b, _ := Gate("13.29.0", "13.28.0"); b {
		t.Fatal("newer than assigned must not block")
	}
	if b, r := Gate("13.27.0", "13.28.0"); !b || r == "" {
		t.Fatal("older version must block with a reason")
	}
	if b, _ := Gate("", "13.28.0"); !b {
		t.Fatal("unknown version must block")
	}
}
