package slug

import "testing"

// The checks stop at the first failure on purpose: each fix reveals the next one.
func TestSlugify(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Hello", "hello"},
		{"Hello World", "hello-world"},
		{"Hello, World!", "hello-world"},
		{"a  -  b", "a-b"},
		{"  --Trim me--  ", "trim-me"},
		{"Crème Brûlée", "creme-brulee"},
	} {
		if got := Slugify(c.in); got != c.want {
			t.Fatalf("Slugify(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
