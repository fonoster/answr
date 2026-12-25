// Package envref has the ${NAME} references of answr.yaml, with the same rules as in Routr and Roomr, and how a secret may
// be written.
package envref

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

// Scheme starts a reference to a secret.
const Scheme = "secret://"

var (
	variable = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(:-([^}]*))?\}`)
	whole    = regexp.MustCompile(`^` + Scheme + `(env/[A-Za-z_][A-Za-z0-9_]*|(file|k8s)/.+)$`)
)

// In says that a text has a reference to a variable.
func In(text string) bool { return variable.MatchString(text) }

// IsSecret says that a text is one whole reference to a secret.
func IsSecret(text string) bool { return whole.MatchString(text) }

// Expand puts the variables in a text, once: a reference in what comes out stays. Missing has the names of those that are
// unset or empty and have no default.
func Expand(text string, lookup func(string) (string, bool)) (out string, missing []string) {
	out = variable.ReplaceAllStringFunc(text, func(reference string) string {
		parts := variable.FindStringSubmatch(reference)
		if value, _ := lookup(parts[1]); value != "" {
			return value
		}
		if parts[2] == "" && !slices.Contains(missing, parts[1]) {
			missing = append(missing, parts[1])
		}
		return parts[3]
	})
	return out, missing
}

// What CheckSecret can find.
var (
	ErrDefault     = errors.New("a secret can't have a default")
	ErrNoReference = errors.New("use ${NAME}, secret://env/NAME or secret://file/<path>")
)

// CheckSecret says what is wrong with how a secret is written, without reading it. The error doesn't repeat the text, which
// may be a key pasted by mistake.
func CheckSecret(text string) error {
	for _, parts := range variable.FindAllStringSubmatch(text, -1) {
		if parts[2] != "" {
			return ErrDefault
		}
	}
	if strings.HasPrefix(text, Scheme) && !whole.MatchString(variable.ReplaceAllString(text, "x")) ||
		!strings.HasPrefix(text, Scheme) && !In(text) {
		return ErrNoReference
	}
	return nil
}
