package seat

import (
	"testing"
)

func TestModelBannerAndApprovedFamily(t *testing.T) {
	prof := Freebuff()

	wrapped := "DeepSeek V4.1 Flash Fast • Balanced · /opt/unified-webapp · /model to\nchange · Chat: New chat\nEnter a coding task\n"
	if got := ModelBanner(wrapped); got != "DeepSeek V4.1 Flash Fast • Balanced · /opt/unified-webapp · /model to change · Chat: New chat" {
		t.Fatalf("wrapped banner = %q", got)
	}
	if got := ApprovedFamily(prof, ModelBanner(wrapped)); got != "deepseek" {
		t.Fatalf("family = %q, want deepseek", got)
	}

	single := "Beam 1.0 · Reflection · coding · New · /opt/x · /model to change · Chat: New chat\nEnter a coding task\n"
	if got := ModelBanner(single); got != "Beam 1.0 · Reflection · coding · New · /opt/x · /model to change · Chat: New chat" {
		t.Fatalf("single banner = %q", got)
	}
	if got := ApprovedFamily(prof, ModelBanner(single)); got != "beam" {
		t.Fatalf("family = %q, want beam", got)
	}

	// Unapproved entry names no approved family.
	unapproved := "Flint 1.1 · Recursive · coding · /opt/x · /model to change · Chat: New chat"
	if got := ApprovedFamily(prof, unapproved); got != "" {
		t.Fatalf("unapproved family = %q, want empty", got)
	}

	// No banner on screen.
	if got := ModelBanner("Enter a coding task\n"); got != "" {
		t.Fatalf("no banner = %q, want empty", got)
	}
	// Menu open: footer is not a banner.
	menu := " choose model \n │ › Beam 1.0 · Reflection · coding · New   │\n ↑↓ choose model · Enter select · Esc cancel\n"
	if got := ModelBanner(menu); got != "" {
		t.Fatalf("menu screen banner = %q, want empty", got)
	}
}
