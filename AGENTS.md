# Working on botzone-cli

- Keep the executable in `cmd/botzone` and implementation packages in `internal`.
- Preserve the Botzone command behavior in CrystaSkills revision d0c8c48 during migration. Maintain the bundled agent instructions in `skills/botzone` alongside the CLI.
- Keep the skill self-contained. Test installation and updates only in temporary projects. Never modify an existing project installation unless the user requests it.
- Use English for help, errors, code comments and commit messages. Preserve original user and platform text.
- Test changes offline with `go test ./...` and `go vet ./...`. Format Go code with gofmt.
- Keep real cookies, keys, private sources, downloaded data and operation records out of tests and version control. Do not contact Botzone in automated tests.
- Preserve account checks, explicit write approval and recovery without resubmission. Do not run live write operations without user authorization.
- Use conventional commit subjects and review the diff before committing. Follow the maintainer's instructions for branches, pushes, PRs and merges.
