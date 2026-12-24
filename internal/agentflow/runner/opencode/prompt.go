package opencode

// AgentPrompt returns a role's system prompt and sampling temperature: the
// same definition opencode runs, for runners that call a model without it.
func AgentPrompt(role string) (string, float64, error) {
	d, err := agentFor(role)
	if err != nil {
		return "", 0, err
	}
	return d.Prompt, d.Temperature, nil
}
