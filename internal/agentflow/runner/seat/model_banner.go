package seat

import "strings"

// ModelBanner returns the seat's banner text as read from a screen capture: the banner line
// that names the current model and holds "/model to change · Chat: New chat", plus the line
// before it when the banner wrapped onto two lines. It returns "" when the screen shows no
// banner (for example while the model menu is open).
func ModelBanner(screen string) string {
	lines := strings.Split(screen, "\n")
	idx := -1
	for i, l := range lines {
		if strings.Contains(l, "/model to change") || strings.Contains(l, "Chat: New chat") {
			idx = i
		}
	}
	if idx < 0 {
		return ""
	}
	parts := []string{strings.TrimSpace(lines[idx])}
	if idx > 0 {
		prev := strings.TrimSpace(lines[idx-1])
		if prev != "" && strings.Contains(prev, " · ") &&
			!strings.Contains(prev, "choose model") &&
			!strings.HasPrefix(prev, "│") &&
			!strings.HasPrefix(prev, ">") &&
			!strings.HasPrefix(prev, "↑") {
			parts = append([]string{prev}, parts...)
		}
	}
	return strings.Join(parts, " ")
}

// ApprovedFamily returns the approved family whose entry the banner names, in its usual or its fast form, or "".
func ApprovedFamily(prof Profile, banner string) string {
	if strings.TrimSpace(banner) == "" {
		return ""
	}
	for _, m := range ApprovedModels(prof) {
		if m.Family != "" && (shows(banner, m.Entry) || shows(banner, m.FastEntry)) {
			return m.Family
		}
	}
	return ""
}

// shows reports whether the banner names a menu entry.
func shows(banner, entry string) bool { return entry != "" && strings.Contains(banner, entry) }
