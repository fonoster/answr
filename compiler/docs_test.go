package compiler

import (
	"os"
	"strings"
	"testing"

	"github.com/fonoster/answr/spec"
)

// The agent file that the docs show can be compiled as it is.
func TestCMP021_TheAgentOfTheDocs(t *testing.T) {
	page, err := os.ReadFile("../docs/YOUR-AGENT.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, found := strings.Cut(string(page), "```yaml\n# agent.yaml\n")
	text, _, ends := strings.Cut(rest, "\n```")
	if !found || !ends {
		t.Fatal("docs/YOUR-AGENT.md shows no agent.yaml")
	}
	a, err := spec.ParseAgent([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PriceOf(a.Build.LLM); err != nil {
		t.Error(err)
	}
	if !strings.Contains(string(page), "answr compile agent.yaml -o "+a.Name+".answr --paid --max-cost ") {
		t.Error("docs/YOUR-AGENT.md doesn't compile it with --paid and --max-cost")
	}
}
