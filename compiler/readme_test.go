package compiler

import (
	"os"
	"strings"
	"testing"

	"github.com/fonoster/answr/spec"
)

// The agent file that the README shows can be compiled as it is.
func TestCMP021_TheAgentOfTheReadme(t *testing.T) {
	readme, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, found := strings.Cut(string(readme), "```yaml\n# agent.yaml\n")
	text, _, ends := strings.Cut(rest, "\n```")
	if !found || !ends {
		t.Fatal("the README shows no agent.yaml")
	}
	a, err := spec.ParseAgent([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PriceOf(a.Build.LLM); err != nil {
		t.Error(err)
	}
	if !strings.Contains(string(readme), "answr compile agent.yaml -o "+a.Name+".answr --paid --max-cost ") {
		t.Error("the README doesn't compile it with --paid and --max-cost")
	}
}
