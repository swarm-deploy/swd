package acp

import (
	"strings"

	"github.com/swarm-deploy/swd/internal/config"
)

// OrcaClient supports Orca's Grok slot.
type OrcaClient struct{}

// ValidLaunch checks the suffix Orca appends after swd flags. The suffix
// cannot override the selected context or access mode.
func (OrcaClient) ValidLaunch(contextName string, args []string) bool {
	if contextName != "" && config.ValidateName(contextName) != nil {
		return false
	}
	if len(args) < 2 || args[0] != "agent" || args[len(args)-1] != "stdio" {
		return false
	}
	args = args[1 : len(args)-1]
	if len(args) > 0 && args[0] == "--always-approve" {
		args = args[1:]
	}
	for len(args) > 0 {
		if len(args) < 2 || args[0] != "--plugin-dir" || args[1] == "" || strings.HasPrefix(args[1], "-") {
			return false
		}
		args = args[2:]
	}
	return true
}

func (OrcaClient) preparePrompt(prompt []block) ([]block, *failure) {
	// Orca can prepend context as separate blocks or merge it into the first text.
	for len(prompt) > 0 && prompt[0].Type == "text" && prompt[0].Text != nil {
		text := stripOrcaNotes(*prompt[0].Text)
		if len(text) == len(*prompt[0].Text) {
			break
		}
		if text != "" {
			prompt[0].Text = &text
			break
		}
		prompt = prompt[1:]
	}

	// Orca sends commands as a single text block, optionally followed by instructions.
	if len(prompt) != 1 || prompt[0].Type != "text" || prompt[0].Text == nil {
		return prompt, nil
	}
	for word := range strings.FieldsSeq(*prompt[0].Text) {
		if strings.EqualFold(word, "/compact") {
			// A normal end_turn would signal successful compaction to Orca.
			return nil, invalid("Manual compaction is not supported. swarm-deploy manages context automatically.")
		}
		break
	}
	return prompt, nil
}
