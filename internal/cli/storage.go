package cli

import (
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/spf13/cobra"
)

func (a *app) storage() {
	g := group(a.root, "storage", "Manage account files. Preview changes before applying them.")
	for _, s := range []struct {
		use, help string
		min, max  int
		write     bool
	}{
		{"usage", "Show capacity and pending uploads", 0, 0, false}, {"list [REMOTE]", "List directory contents", 0, 1, false},
		{"mkdir REMOTE", "Create a directory and any missing parents", 1, 1, true},
		{"upload LOCAL REMOTE", "Upload and verify a local file", 2, 2, true},
		{"download REMOTE OUT", "Download to a new local file", 2, 2, false},
		{"verify LOCAL REMOTE", "Compare size and SHA-256", 2, 2, false},
		{"copy REMOTE TARGET", "Copy to a new path", 2, 2, true}, {"move REMOTE TARGET", "Move after verifying the copy", 2, 2, true},
		{"rename REMOTE NAME", "Rename within the current directory", 2, 2, true},
		{"delete REMOTE [CONFIRMATION]", "Delete a file or directory. Confirm nonempty directories separately.", 1, 2, true},
	} {
		c := a.command(g, s.use, s.help, s.min, s.max, func(cmd *cobra.Command, args []string) (any, error) {
			q := bz.StorageRequest{Action: cmd.Name(), Remote: arg(args, 0)}
			var confirmation string
			switch q.Action {
			case "upload", "verify":
				q.Local, q.Remote = args[0], args[1]
			case "download":
				q.Out = args[1]
			case "delete":
				confirmation = arg(args, 1)
			case "copy", "move", "rename":
				q.Target = args[1]
				if e := bz.RemotePath(q.Target); e != nil {
					return nil, Usage(e.Error())
				}
			}
			if q.Action != "list" && q.Action != "usage" {
				if e := bz.RemotePath(q.Remote); e != nil {
					return nil, Usage(e.Error())
				}
			}
			if s.write {
				w, e := writeOptions(cmd, confirmation)
				if e != nil {
					return nil, e
				}
				q.WriteOptions = w
			}
			return a.client.Storage(q)
		})
		if s.write {
			writeFlags(c, false)
		}
	}
}
