package cli

import (
	"strconv"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

type usageError string

func (e usageError) Error() string { return string(e) }

// Usage marks an argument error whose message is safe to print verbatim.
func Usage(message string) error { return usageError(message) }

// Reject repeated flags instead of silently using the last account or filter.
func flagOnce(flags *pflag.FlagSet, name, usage string) {
	flags.Var(&singleValue{}, name, usage)
}

type singleValue struct {
	set bool
	val string
}

func (v *singleValue) Type() string   { return "value" }
func (v *singleValue) String() string { return v.val }

func (v *singleValue) Set(s string) error {
	if v.set {
		return Usage("Specify this option only once.")
	}
	v.set = true
	v.val = s
	return nil
}

func value(cmd *cobra.Command, key string) string {
	if flag := cmd.Flags().Lookup(key); flag != nil {
		return flag.Value.String()
	}
	return ""
}

func enabled(cmd *cobra.Command, key string) bool {
	return value(cmd, key) == "true"
}

func arg(args []string, index int) string {
	if index < len(args) {
		return args[index]
	}
	return ""
}

func positive(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, Usage("Use a positive integer.")
	}
	return n, nil
}

func validateID(s string) error {
	if !bz.ValidID(s) {
		return Usage("Enter the full ID (24 lowercase hexadecimal characters).")
	}
	return nil
}
