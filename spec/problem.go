package spec

import "strings"

// The codes a Problem can have.
const (
	CodeSyntax          = "syntax"
	CodeSchema          = "schema"
	CodeUnknownRef      = "unknown_ref"
	CodeMissingBranch   = "missing_branch"
	CodeMissingArgument = "missing_argument"
	CodeMissingLine     = "missing_line"
	CodeValueNotKnown   = "value_not_known"
	CodeDuplicateID     = "duplicate_id"
	CodeMissingIntent   = "missing_intent"
	CodeNotCollected    = "not_collected"
	CodeNewerFormat     = "newer_format"
)

// Problem is one thing wrong with a document.
type Problem struct {
	Code    string // one of the Code constants
	Path    string // JSON Pointer to the place, "" for the whole document. Its long names are cut, see short
	Message string // for a person
}

// maxShown is how many characters a problem shows of a name or value. The formats set no limit on names, and a hundred
// problems can be about the same one.
const maxShown = 80

// short cuts a name or value of a document for a problem.
func short(text string) string {
	characters := 0
	for i := range text {
		if characters == maxShown {
			return text[:i] + "…"
		}
		characters++
	}
	return text
}

// Problems is the error ParseAgent, ParseGraph and ParseManifest return for an invalid document.
type Problems []Problem

// Error has one line per problem.
func (p Problems) Error() string {
	lines := make([]string, len(p))
	for i, problem := range p {
		place := problem.Path
		if place == "" {
			place = "document"
		}
		lines[i] = place + ": " + problem.Message + " (" + problem.Code + ")"
	}
	return strings.Join(lines, "\n")
}
