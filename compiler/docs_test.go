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
	text, err := os.ReadFile("../examples/my-agent.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "```yaml\n"+string(text)+"```\n") {
		t.Error("docs/YOUR-AGENT.md doesn't show examples/my-agent.yaml as it is")
	}
	readme, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	top, _, _ := strings.Cut(string(text), "tools:\n")
	if !strings.Contains(string(readme), "```yaml\n"+top+"# ... and its tools\n```\n") {
		t.Error("README.md doesn't show the top of examples/my-agent.yaml as it is")
	}
	a, err := spec.ParseAgent(text)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PriceOf(a.Build.LLM); err != nil {
		t.Error(err)
	}
	if !strings.Contains(string(page), "answr compile my-agent.yaml -o "+a.Name+".answr --paid --max-cost ") {
		t.Error("docs/YOUR-AGENT.md doesn't compile it with --paid and --max-cost")
	}
}
