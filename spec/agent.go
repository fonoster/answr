package spec

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
)

// Agent is an agent file, the source a person writes. See agent.md.
type Agent struct {
	Answr          string            `json:"answr"`
	Name           string            `json:"name"`
	Language       string            `json:"language"`
	Timezone       string            `json:"timezone,omitzero"`
	SystemPrompt   string            `json:"systemPrompt"`
	FirstMessage   string            `json:"firstMessage"`
	GoodbyeMessage string            `json:"goodbyeMessage"`
	Context        map[string]Schema `json:"context,omitzero"`
	Tools          []AgentTool       `json:"tools,omitzero"`
	Build          BuildModels       `json:"build,omitzero"`
	Call           CallModels        `json:"call,omitzero"`
	Policy         Policy            `json:"policy"`
	Evals          Evals             `json:"evals,omitzero"`
}

// Schema is a JSON Schema, as the document has it.
type Schema map[string]any

// BuildModels are the models that work before the call, each as provider/model.
type BuildModels struct {
	LLM   string `json:"llm,omitzero"`
	Judge string `json:"judge,omitzero"`
}

// CallModels are the models that work during the call, each as provider/model.
type CallModels struct {
	LLM   string `json:"llm,omitzero"` // empty for backup lines only
	STT   string `json:"stt,omitzero"`
	Voice string `json:"voice,omitzero"` // also records the replies
}

// AgentTool is a tool as the agent file declares it.
type AgentTool struct {
	Name        string                `json:"name"`
	Description string                `json:"description"`
	Effect      string                `json:"effect"`
	Parameters  Schema                `json:"parameters"`
	Outcomes    Ordered[AgentOutcome] `json:"outcomes"`
}

// AgentOutcome is one answer of a tool, with a JSON Schema for each field.
type AgentOutcome struct {
	Description string            `json:"description,omitzero"`
	Fields      map[string]Schema `json:"fields,omitzero"`
	When        *When             `json:"when,omitzero"`
}

// Evals are the scripted and simulated calls that prove the agent.
type Evals struct {
	// ToolResults are what the tools pretend to answer. The first one whose Parameters the call has, answers. Each has a Result.
	ToolResults []EvalTool   `json:"toolResults,omitzero"`
	Scenarios   []Scenario   `json:"scenarios,omitzero"`
	Simulations []Simulation `json:"simulations,omitzero"`
}

// EvalResult is what a tool answers in an eval.
type EvalResult struct {
	Outcome string         `json:"outcome"`
	Fields  map[string]any `json:"fields,omitzero"`
}

// EvalTool is a tool call an eval expects.
type EvalTool struct {
	Tool       string         `json:"tool"`
	Parameters map[string]any `json:"parameters,omitzero"`
	Result     *EvalResult    `json:"result,omitzero"`
}

// Scenario is a scripted call.
type Scenario struct {
	Ref          string         `json:"ref"`
	Description  string         `json:"description,omitzero"`
	Context      map[string]any `json:"context,omitzero"`
	Conversation []EvalTurn     `json:"conversation"`
}

// EvalTurn is one sentence of the caller and what must follow.
type EvalTurn struct {
	UserInput string       `json:"userInput"`
	Expected  EvalExpected `json:"expected"`
}

// EvalExpected is what must follow a turn. An absent key isn't checked.
type EvalExpected struct {
	Text   *EvalText  `json:"text,omitzero"`
	Tools  []EvalTool `json:"tools,omitzero"`
	OffMap *bool      `json:"offMap,omitzero"`
	Ended  *bool      `json:"ended,omitzero"`
}

// EvalText is the reply an eval expects: EXACT, CONTAINS or SIMILAR.
type EvalText struct {
	Type     string `json:"type"`
	Response string `json:"response"`
}

// Simulation is a call where a model plays the caller.
type Simulation struct {
	Ref      string              `json:"ref"`
	Caller   string              `json:"caller"`
	Goal     string              `json:"goal"`
	Expected *SimulationExpected `json:"expected,omitzero"`
}

// SimulationExpected is what must have happened by the end of a simulation.
type SimulationExpected struct {
	Tools []EvalTool `json:"tools,omitzero"`
}

// UnmarshalJSONFrom applies the default policy, also when the file has none.
func (a *Agent) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	type plain Agent
	*a = Agent{Policy: defaultPolicy}
	return json.UnmarshalDecode(dec, (*plain)(a))
}
