package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/StarRainer/botzone-cli/internal/skill"
)

// skill registers the offline installer separately from Botzone account commands.
func (a *app) skill() {
	guides := group(a.root, "skill", "Install the bundled Botzone guide for coding agents")
	guides.Example = "  botzone skill install --project ."

	install := a.command(guides, "install --project DIR", "Install the guide in a project", 0, 0, installSkill)
	install.Long = `Install the bundled guide under DIR/.agents/skills/botzone.
DIR must be an existing project directory. No sign-in or network is required.

An identical installation is left unchanged. If files differ, review them
before using --update. This moves the entire old directory, including any
local changes, to DIR/.agents/backups/bz-*/botzone before replacement.`
	install.Example = `  botzone skill install --project .
  botzone skill install --project ../my-project --update`
	flagOnce(install.Flags(), "project", "Existing project directory (required)")
	install.Flags().Bool("update", false, "Back up and replace a different installation")
}

// installSkill requires an explicit path so a missing option never writes to the working directory.
func installSkill(cmd *cobra.Command, _ []string) (any, error) {
	project := value(cmd, "project")
	if strings.TrimSpace(project) == "" {
		return nil, Usage("Specify an existing project with --project DIR.")
	}
	return skill.Install(project, enabled(cmd, "update"))
}
