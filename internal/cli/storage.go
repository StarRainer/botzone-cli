package cli

import (
	"github.com/spf13/cobra"

	"github.com/StarRainer/botzone-cli/internal/storage"
)

// storage registers file operations and adds approval flags only for remote changes.
func (a *app) storage() {
	files := group(a.root, "storage", "Inspect account files and preview remote changes")
	files.Long = `Sign in and run "botzone storage list" to see the root directory.
Use paths relative to that root with / separators for REMOTE and TARGET.
LOCAL and OUT are paths on this machine.

Remote changes require a preview. Downloads write new local files directly.
After an interruption, inspect next_command in the error report.
Run "botzone storage usage" to find pending file uploads.`
	files.Example = `  botzone storage list
  botzone storage upload test.txt demo/test.txt
  botzone storage verify test.txt demo/test.txt`

	usage := a.command(files, "usage",
		"Show storage capacity and pending uploads", 0, 0, a.storageAction)
	usage.Long = `Check space and pending_uploads for the current account. For a pending
file, run "botzone storage verify LOCAL REMOTE" with the original paths.`

	list := a.command(files, "list [REMOTE]",
		"List a directory or the storage root", 0, 1, a.storageAction)
	list.Example = `  botzone storage list
  botzone storage list demo`

	download := a.command(files, "download REMOTE OUT",
		"Download to a new local file", 2, 2, a.storageAction)
	download.Example = "  botzone storage download demo/test.txt copy.txt"

	verify := a.command(files, "verify LOCAL REMOTE",
		"Compare size and SHA-256", 2, 2, a.storageAction)
	verify.Long = `Compare the local and remote file without uploading anything. A match with
the original upload digest also resolves its pending record on this machine.`
	verify.Example = "  botzone storage verify test.txt demo/test.txt"

	upload := a.command(files, "upload LOCAL REMOTE",
		"Preview a file upload", 2, 2, a.storageAction)
	upload.Long = `Supply a regular local file and the full remote path, including the file name.
A remote file with different content cannot be overwritten.
If phase is mkdir, use next_command to list the parent and check whether
the directory was created. No file data was sent in that phase.
Run "botzone storage usage" to find pending uploads. For a pending file,
use "botzone storage verify LOCAL REMOTE" with the original paths.
Do not resubmit an unconfirmed upload.`
	upload.Example = "  botzone storage upload test.txt demo/test.txt"

	mkdir := a.command(files, "mkdir REMOTE",
		"Preview creating a directory and missing parents", 1, 1, a.storageAction)
	mkdir.Example = "  botzone storage mkdir demo/archive"

	duplicate := a.command(files, "copy REMOTE TARGET",
		"Preview a copy to a new remote path", 2, 2, a.storageAction)
	duplicate.Example = "  botzone storage copy demo/test.txt demo/backup.txt"

	move := a.command(files, "move REMOTE TARGET",
		"Preview a move to a new remote path", 2, 2, a.storageAction)
	move.Long = `The original is removed only after the copy is verified. If interrupted,
check both paths with "botzone storage list" before taking further action.`
	move.Example = "  botzone storage move demo/test.txt demo/archive/test.txt"

	rename := a.command(files, "rename REMOTE NAME",
		"Preview a rename within a directory", 2, 2, a.storageAction)
	rename.Example = "  botzone storage rename demo/test.txt final.txt"

	remove := a.command(files, "delete REMOTE [CONFIRMATION]",
		"Preview deletion of a file or directory", 1, 2, a.storageAction)
	remove.Long = `Check the contents with "botzone storage list" before deleting a directory.
Deleting a nonempty directory also deletes its contents. Obtain separate
approval and pass the preview's confirmation code as CONFIRMATION only
with --apply.`
	remove.Example = `  botzone storage delete demo/test.txt
  botzone storage delete demo/archive`

	for _, cmd := range []*cobra.Command{upload, mkdir, duplicate, move, rename, remove} {
		writeFlags(cmd, false)
	}
}

// storageAction maps local and remote paths and validates remote destinations.
func (a *app) storageAction(cmd *cobra.Command, args []string) (any, error) {
	request := storage.Request{Action: cmd.Name(), Remote: arg(args, 0)}
	var confirmation string
	switch request.Action {
	case "upload", "verify":
		request.Local, request.Remote = args[0], args[1]
	case "download":
		request.Out = args[1]
	case "delete":
		confirmation = arg(args, 1)
	case "copy", "move", "rename":
		request.Target = args[1]
		if err := storage.RemotePath(request.Target); err != nil {
			return nil, Usage(err.Error())
		}
	}
	if request.Action != "list" && request.Action != "usage" {
		if err := storage.RemotePath(request.Remote); err != nil {
			return nil, Usage(err.Error())
		}
	}
	if cmd.Flags().Lookup("apply") != nil {
		options, err := writeOptions(cmd, confirmation)
		if err != nil {
			return nil, err
		}
		request.WriteOptions = options
	}
	return storage.Run(a.client, request)
}
