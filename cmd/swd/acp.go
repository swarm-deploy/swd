package main

import "github.com/swarm-deploy/swd/internal/acp"

const acpHelp = `Usage: swd assistant acp [--context NAME] [--read-only]
       swd assistant acp orca [options] agent ... stdio
Connect an ACP v1 client over stdin/stdout. Sign in separately with swd login.
The selected context is fixed until exit. --read-only limits new and saved chats
to read-only mode. This command leaves swd assistant --continue unchanged.`

const orcaHelp = `Usage: swd assistant acp orca [--context NAME] [--read-only] agent [--always-approve] [--plugin-dir DIR]... stdio
In Orca's Grok Command, enter the absolute path to swd followed by:
  assistant acp orca --context stage --read-only
Orca appends agent through stdio. Its options never change the context or access mode.
Manual /compact is unsupported. Use /clear in Orca to start a new chat.`

func selectACPClient(args []string) (acp.ACPClient, string, []string) {
	if len(args) > 0 && args[0] == "orca" {
		return acp.OrcaClient{}, orcaHelp, args[1:]
	}
	return acp.DefaultClient{}, acpHelp, args
}
