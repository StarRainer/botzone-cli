package cli

import (
	"github.com/spf13/cobra"

	"github.com/StarRainer/botzone-cli/internal/bot"
)

// pending lists operations from both the Bot and ladder journals. File uploads
// have their own recovery commands because they are identified by remote path.
func (a *app) pending(bots *cobra.Command) {
	pending := a.command(bots, "pending", "Find unresolved Bot and ladder changes", 0, 0,
		func(*cobra.Command, []string) (any, error) {
			return bot.Pending(a.client)
		})
	pending.Long = `Verify the signed-in account online and list its local pending operations.
Use next_command as an argument list to check each result without resubmitting.
For interrupted uploads, see "botzone storage usage".`
}
