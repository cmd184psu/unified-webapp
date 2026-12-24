package model

import "testing"

func TestKeepsWording(t *testing.T) {
	cases := []struct {
		before, after string
		want          bool
	}{
		{"A loan lasts 7 days, Sundays included.", "A loan lasts 7 days, Sundays included, and can be extended once.", true},
		{"A loan lasts 7 days, Sundays included.", "A loan lasts 7 days and can be extended once.", false},
		{"Skipped lines end with exit code 0 and one line on standard error is printed by the program.", "Skipped lines end with exit code 1 and one line on standard error is printed by the program.", false},
		{"The program prints the field `skipped` as a whole number in the summary it writes.", "The program prints the field as a whole number in the summary it writes.", false},
		{"A member who brought a tool back late may not borrow another tool until the block is over.", "A member who brought a tool back late may borrow another tool until the block is over.", false},
		{"Times look like `1:07.5`.", "Times look like `1:07.5`, with one decimal.", true},
		{"", "A line another answer took out.", false},
		{"A loan lasts 7 days.", "", false},
	}
	for _, c := range cases {
		if got := KeepsWording(c.before, c.after); got != c.want {
			t.Errorf("KeepsWording(%q, %q) = %v, want %v", c.before, c.after, got, c.want)
		}
	}
}
