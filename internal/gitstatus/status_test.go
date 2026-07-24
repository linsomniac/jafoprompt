package gitstatus

import "testing"

func TestParsePorcelainV2(t *testing.T) {
	input := []byte("# branch.oid 0123456789abcdef\n# branch.head topic\n# branch.upstream origin/topic\n# branch.ab +2 -3\n1 .M N... 100644 100644 100644 abc abc file\n")
	got, err := ParsePorcelainV2(input)
	if err != nil {
		t.Fatal(err)
	}
	if got.Branch != "topic" || !got.Dirty || got.Ahead != 2 || got.Behind != 3 {
		t.Fatalf("unexpected status: %+v", got)
	}
}

func TestParseDetached(t *testing.T) {
	input := []byte("# branch.oid 0123456789abcdef\n# branch.head (detached)\n")
	got, err := ParsePorcelainV2(input)
	if err != nil {
		t.Fatal(err)
	}
	if got.Branch != "0123456" {
		t.Fatalf("detached branch = %q", got.Branch)
	}
}
