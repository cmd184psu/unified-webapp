package coord

import (
	"strings"
	"testing"
)

func TestASeatIsSentNoPathThatWasNotConfigured(t *testing.T) {
	text := "# Queue\n\n## CURRENT TASK: TASK-724  TEXTMAP-1 text view\n"
	got := seatOf("deepseek4", KindFreebuff).Suggest(text, true, MessageOptions{QueueFile: "/q/deepseek4.md"})
	if strings.Contains(got.Message, "~/work") || strings.Contains(got.Message, "START-HERE") {
		t.Fatalf("message names a file nobody set up:\n%s", got.Message)
	}
	if !strings.HasPrefix(got.Message, "Read your queue file /q/deepseek4.md") {
		t.Fatalf("message = %q", got.Message)
	}
}
