// Package skills bundles the agent instructions that ship with the CLI.
package skills

import (
	"embed"
	"io/fs"
)

//go:embed botzone/SKILL.md botzone/agents/openai.yaml botzone/references/*.md
var guides embed.FS

// Botzone returns the installable files with SKILL.md at the root.
func Botzone() fs.FS {
	files, err := fs.Sub(guides, "botzone")
	if err != nil {
		// A missing guide would fail the go:embed directive at build time.
		panic(err)
	}
	return files
}
