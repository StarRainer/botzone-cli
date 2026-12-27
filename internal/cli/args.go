package cli

import (
	"strconv"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

type usageError string

// Error returns the message that can be shown directly to the user.
func (e usageError) Error() string { return string(e) }

// Usage marks an argument error whose message is safe to print verbatim.
func Usage(message string) error { return usageError(message) }

// flagOnce rejects repeated options so a later value cannot override the first.
func flagOnce(flags *pflag.FlagSet, name, usage string) {
	flags.Var(&singleValue{}, name, usage)
}

type singleValue struct {
	set bool
	val string
}

// Type supplies pflag's default name for the option argument.
func (v *singleValue) Type() string { return "value" }

// String returns the supplied argument or an empty string before the first use.
func (v *singleValue) String() string { return v.val }

// Set accepts one argument and rejects duplicates, even if the values match.
func (v *singleValue) Set(s string) error {
	if v.set {
		return Usage("Specify this option only once.")
	}
	v.set = true
	v.val = s
	return nil
}

// value reads an option as text and returns an empty string for an unknown flag.
func value(cmd *cobra.Command, key string) string {
	if flag := cmd.Flags().Lookup(key); flag != nil {
		return flag.Value.String()
	}
	return ""
}

// enabled treats a missing boolean option as false.
func enabled(cmd *cobra.Command, key string) bool {
	return value(cmd, key) == "true"
}

// arg returns an empty string when the optional argument was omitted.
func arg(args []string, index int) string {
	if index < len(args) {
		return args[index]
	}
	return ""
}

// positive rejects invalid or nonpositive counts, ranks and wait times.
func positive(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, Usage("Use a positive integer.")
	}
	return n, nil
}

// validateID requires a full Botzone ID and never echoes an invalid argument.
func validateID(s string) error {
	if !bz.ValidID(s) {
		return Usage("Enter the full ID (24 lowercase hexadecimal characters).")
	}
	return nil
}
