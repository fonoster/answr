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
	CodeUnsetVariable   = "unset_variable"
	CodeBadSecret       = "bad_secret"
)

// Problem is one thing wrong with a document.
type Problem struct {
	Code    string // one of the Code constants
	Path    string // JSON Pointer to the place, "" for the whole document. Its long names are cut, see limit.Short
	Message string // for a person
}

// Problems is the error ParseAgent, ParseGraph, ParseManifest and ParseServer return for an invalid document.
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
