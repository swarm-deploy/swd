package acp

// ACPClient defines the launch and prompt rules for one ACP connection.
type ACPClient interface {
	// ValidLaunch checks the context name and arguments left after parsing swd flags.
	ValidLaunch(contextName string, args []string) bool
	// preparePrompt returns the user blocks before resolving Assistant choices.
	preparePrompt(prompt []block) ([]block, *failure)
}

// DefaultClient uses standard ACP without client-specific commands.
type DefaultClient struct{}

// ValidLaunch accepts only swd flags.
func (DefaultClient) ValidLaunch(_ string, args []string) bool {
	return len(args) == 0
}

func (DefaultClient) preparePrompt(prompt []block) ([]block, *failure) {
	return prompt, nil
}
