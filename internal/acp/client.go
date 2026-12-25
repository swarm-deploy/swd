package acp

// ACPClient defines the launch and prompt rules for one ACP connection.
type ACPClient interface {
	// ValidLaunch checks the context name and arguments left after parsing swd flags.
	ValidLaunch(contextName string, args []string) bool
	// validatePrompt checks the original blocks before resolving Assistant choices.
	validatePrompt(prompt []block) *failure
}

// DefaultClient uses standard ACP without client-specific commands.
type DefaultClient struct{}

// ValidLaunch accepts only swd flags.
func (DefaultClient) ValidLaunch(_ string, args []string) bool {
	return len(args) == 0
}

func (DefaultClient) validatePrompt([]block) *failure {
	return nil
}
