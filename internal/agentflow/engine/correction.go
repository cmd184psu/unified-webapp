package engine

import (
	"os"
	"path/filepath"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// previousReplyFile holds a rejected answer beside its stage, for a model that opens files.
const previousReplyFile = "previous-reply.txt"

// correctionPrompt asks for a corrected answer after one that AF could not accept. A session still knows
// what it said. A seat reads a prompt of limited length, so it opens its answer as a file. Any other model
// finds its answer in the prompt.
func (e *Engine) correctionPrompt(req runner.Request, prompt string, res runner.Result, fault error) (string, error) {
	correction := schema.CorrectiveMessage(fault)
	if res.SessionID != "" {
		return correction, nil
	}
	if !e.isSeatAPI(req.Backend.APIType) {
		return prompt + "\n\n---\n\nYour previous reply:\n\n" + res.Final + "\n\n---\n\n" + correction, nil
	}
	kept := filepath.Join(req.StageDir, previousReplyFile)
	if err := os.WriteFile(kept, []byte(res.Final), 0o600); err != nil {
		return "", err
	}
	return prompt + "\n\n---\n\nYou have answered this already. Your answer is in the file " + kept +
		". Start from it: correct what is named below and change nothing else.\n\n" + correction, nil
}
