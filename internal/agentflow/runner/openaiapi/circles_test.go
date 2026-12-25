package openaiapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAModelThatThinksInCirclesIsNoticed(t *testing.T) {
	for _, tc := range []struct {
		name string
		line string
		want bool
	}{
		{"the same question about each thing", "Now, let's check if there are any issues with part %d. Good.\n\n", true},
		{"short lines", "- part %d\n", false},
		{"different lines", "%d: this line starts with a number of its own\n", false},
	} {
		c, noticed := &circles{}, 0
		for i := 1; i <= 200 && noticed == 0; i++ {
			for _, piece := range strings.SplitAfter(fmt.Sprintf(tc.line, i), " ") {
				if c.add(piece) {
					noticed = i
				}
			}
		}
		if (noticed > 0) != tc.want || noticed > circleLines {
			t.Errorf("%s: noticed at line %d", tc.name, noticed)
		}
	}
}

// goesInCircles is a model whose first reply never ends. Its second one is the answer.
type goesInCircles struct {
	calls int
	heard string
}

func (g *goesInCircles) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.calls++
	fl := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	if g.calls == 1 {
		for i := 0; i < 100000 && r.Context().Err() == nil; i++ {
			sseChunk(w, fl, deltaChunk(map[string]any{"reasoning_content": fmt.Sprintf("Now, let's check if there are any issues with part %d. Good.\n\n", i)}, ""))
		}
		return
	}
	body, _ := io.ReadAll(r.Body)
	g.heard = string(body)
	sseChunk(w, fl, deltaChunk(map[string]any{"content": "the answer"}, "stop"))
	fmt.Fprint(w, "data: [DONE]\n\n")
}

// The reply is stopped, and the model is asked for its answer.
func TestAReplyThatGoesInCirclesIsStopped(t *testing.T) {
	g := &goesInCircles{}
	a, req, stage, _ := streamFixture(t, g.ServeHTTP, time.Minute)
	res, err := a.Run(context.Background(), req)
	if err != nil || res.Final != "the answer" || g.calls != 2 {
		t.Fatalf("%q after %d calls, %v", res.Final, g.calls, err)
	}
	if !strings.Contains(g.heard, "give your final answer now") {
		t.Error("the model was not asked for its answer")
	}
	stopped := false
	for _, ev := range readEventsFile(t, stage) {
		stopped = stopped || ev["type"] == "step_finish" && ev["reason"] == finishCircles
	}
	if !stopped {
		t.Error("the stage's log does not say why the reply was stopped")
	}
}
