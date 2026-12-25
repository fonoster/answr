package compiler

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fonoster/answr/providers"
)

// ErrOverLimit says that the next request could cost more than what is left of LLM.MaxCost.
var ErrOverLimit = errors.New("stopped at the spending limit")

// ErrNoPrice says that a limit can't be kept, since nobody knows what the model costs.
var ErrNoPrice = errors.New("there is no price")

// Price is what a model costs, in dollars for a million tokens.
type Price struct {
	Input, Output float64
	MaxInput      int // the tokens of input up to which it holds. 0 is any number
}

// prices are of the standard tier. Where writing to the provider's cache costs more than plain input, Input is that, because
// it is the provider who decides what goes there.
var prices = map[string]Price{
	// Read on 2026-12-25 at https://platform.claude.com/docs/en/about-claude/pricing, with the context window. Its cache is only
	// written when a request asks for it.
	"anthropic/claude-opus-5-6": {Input: 4, Output: 20, MaxInput: 1_000_000},
	// Read on 2026-12-25 at https://developers.openai.com/api/docs/pricing. Longer requests cost more.
	"openai/gpt-6.2-astra": {Input: 10, Output: 40, MaxInput: 272_000},
	"openai/gpt-6.2-sol":   {Input: 2.50, Output: 10, MaxInput: 272_000},
	// Read on 2026-12-25 at https://console.groq.com/docs/model/openai/gpt-oss-20b, with the context window.
	"groq/openai/gpt-oss-20b": {Input: 0.17, Output: 0.36, MaxInput: 131_072},
}

// PriceOf gives the price of a provider/model.
func PriceOf(model string) (Price, error) {
	p, ok := prices[model]
	if !ok {
		return Price{}, fmt.Errorf("%w for %s, so a spending limit can't be kept. There is one for %s",
			ErrNoPrice, model, strings.Join(slices.Sorted(maps.Keys(prices)), ", "))
	}
	return p, nil
}

func (p Price) of(u providers.Usage) float64 {
	return (p.Input*float64(u.InputTokens) + p.Output*float64(u.OutputTokens)) / 1e6
}

// aroundText is more than the tokens that a provider adds around the text of a request.
const aroundText = 1000

// most is what a request can use at the most. A token is at least one byte of text.
func most(r providers.Request) providers.Usage {
	in := aroundText + len(r.System)
	for _, m := range r.Messages {
		in += len(m.Text)
	}
	return providers.Usage{InputTokens: in, OutputTokens: r.MaxTokens}
}

// allow gives the most that a request can cost, or an error when that could go over the limit.
func (l *LLM) allow(step string, r providers.Request) (float64, error) {
	u := most(r)
	if l.Price.MaxInput > 0 && u.InputTokens > l.Price.MaxInput {
		return 0, fmt.Errorf("%w for a request as long as %s: up to %d tokens, and the price of %s is for %d",
			ErrNoPrice, step, u.InputTokens, l.Model, l.Price.MaxInput)
	}
	cost := l.Price.of(u)
	if l.Spent+cost > l.MaxCost {
		return 0, fmt.Errorf("%w: %s could cost up to $%.4f, and $%.4f of $%.4f is left", ErrOverLimit, step, cost, l.MaxCost-l.Spent, l.MaxCost)
	}
	return cost, nil
}

// spend counts a request that was sent. When the provider doesn't say what it used, it may still have charged for it, unless
// it refused the request.
func (l *LLM) spend(cost float64, used providers.Usage, err error) {
	l.Used.InputTokens += used.InputTokens
	l.Used.OutputTokens += used.OutputTokens
	failed, ok := errors.AsType[*providers.Error](err)
	switch {
	case ok && failed.Status >= 400 && failed.Status < 500:
	case used.InputTokens == 0 || used.OutputTokens == 0:
		l.Spent += cost
	default:
		l.Spent += l.Price.of(used)
	}
}
