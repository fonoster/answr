// Package cli has what the commands share.
package cli

import "flag"

// Parse parses flags wherever they are among the arguments, and gives the other arguments. The flag package alone stops
// at the first one that isn't a flag.
func Parse(flags *flag.FlagSet, args []string) ([]string, error) {
	var others []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		if flags.NArg() == 0 {
			return others, nil
		}
		others = append(others, flags.Arg(0))
		args = flags.Args()[1:]
	}
}
