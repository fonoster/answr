package compiler

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fonoster/answr/providers"
)

// dollar is a price at which a request can cost one dollar at the most.
var dollar = Price{Output: 1e6 / float64(maxTokens)}

func TestCMP008_StopsAtTheLimit(t *testing.T) {
	a := readAgent(t, dental)
	_, answers := recorded(t, dental)
	half := providers.Usage{InputTokens: 10, OutputTokens: maxTokens / 2}
	for _, c := range []struct {
		limit float64
		asked int
	}{
		{0.99, 0}, // the first one could go over it
		{1, 1},
		{3, 5}, // 2.50 is spent, and the next one could make it 3.50
	} {
		ask := &inOrder{answers: answers, used: half}
		l := &LLM{Model: "test/one", Ask: ask, Dir: t.TempDir(), Price: dollar, MaxCost: c.limit}
		_, err := Write(t.Context(), a, l)
		if !errors.Is(err, ErrOverLimit) || len(ask.asked) != c.asked || l.Asked != c.asked || l.Spent != float64(c.asked)/2 {
			t.Errorf("a limit of %v: got %v after %d requests and $%v", c.limit, err, len(ask.asked), l.Spent)
		}
		// What was paid for isn't asked again.
		ask = &inOrder{answers: answers[c.asked:], used: half}
		l = &LLM{Model: "test/one", Ask: ask, Dir: l.Dir, Price: dollar, MaxCost: 9}
		if _, err := Write(t.Context(), a, l); err != nil || len(ask.asked) != len(answers)-c.asked {
			t.Errorf("after a limit of %v: got %v after %d requests", c.limit, err, len(ask.asked))
		}
	}

	// A repair is one more request.
	ask := &inOrder{answers: []string{"no", "no", "no"}, used: half}
	l := &LLM{Model: "test/one", Ask: ask, Dir: t.TempDir(), Price: dollar, MaxCost: 1.5}
	if _, err := Write(t.Context(), a, l); !errors.Is(err, ErrOverLimit) || !strings.Contains(err.Error(), "draft.repair.2") || len(ask.asked) != 2 {
		t.Errorf("repairs: got %v after %d requests", err, len(ask.asked))
	}

	// The input counts too: one token for each byte, and what goes around it.
	r := ask.asked[0]
	most := len(r.System) + len(r.Messages[0].Text) + aroundText
	for _, c := range []struct {
		price Price
		limit int
		want  error
		asked int
	}{
		{Price{Input: 1e6}, most, ErrOverLimit, 1},
		{Price{Input: 1e6}, most - 1, ErrOverLimit, 0},
		{Price{Input: 1e6, MaxInput: most - 1}, 2 * most, ErrNoPrice, 0},
	} {
		ask := &inOrder{answers: answers, used: providers.Usage{InputTokens: most, OutputTokens: 1}}
		_, err := Write(t.Context(), a, &LLM{Model: "test/one", Ask: ask, Dir: t.TempDir(), Price: c.price, MaxCost: float64(c.limit)})
		if !errors.Is(err, c.want) || len(ask.asked) != c.asked {
			t.Errorf("%+v and a limit of %d: got %v after %d requests", c.price, c.limit, err, len(ask.asked))
		}
	}
}

// fails answers until its last request.
type fails struct {
	inOrder
	used providers.Usage
	err  error
}

func (l *fails) Complete(ctx context.Context, r providers.Request) (providers.Completion, error) {
	if len(l.answers) == 0 {
		return providers.Completion{Usage: l.used}, l.err
	}
	return l.inOrder.Complete(ctx, r)
}

// A request that fails can cost money. When nobody says how much, it counts as the most it can be.
func TestCMP010_CountsWhatAFailureCosts(t *testing.T) {
	a := readAgent(t, dental)
	_, answers := recorded(t, dental)
	quarter := providers.Usage{InputTokens: 10, OutputTokens: maxTokens / 4}
	for _, c := range []struct {
		name string
		used providers.Usage
		err  error
		cost float64
	}{
		{"it ran out of tokens", quarter, &providers.Error{Kind: providers.KindIncomplete, Status: 200}, 0.25},
		{"no usage", providers.Usage{}, &providers.Error{Kind: providers.KindBadAnswer, Status: 200}, 1},
		{"no answer", providers.Usage{}, &providers.Error{Kind: providers.KindUnavailable}, 1},
		{"a broken provider", providers.Usage{}, &providers.Error{Kind: providers.KindUnavailable, Status: 502}, 1},
		{"stopped by the user", providers.Usage{}, context.Canceled, 1},
		{"a wrong key", providers.Usage{}, &providers.Error{Kind: providers.KindAuth, Status: 401}, 0},
		{"too many requests", providers.Usage{}, &providers.Error{Kind: providers.KindUnavailable, Status: 429}, 0},
	} {
		ask := &fails{inOrder{answers: answers[:2], used: quarter}, c.used, c.err}
		l := &LLM{Model: "test/one", Ask: ask, Dir: t.TempDir(), Price: dollar, MaxCost: 5}
		_, err := Write(t.Context(), a, l)
		if !errors.Is(err, c.err) || l.Asked != 3 || l.Spent != 0.5+c.cost {
			t.Errorf("%s: got %v after %d requests and $%v", c.name, err, l.Asked, l.Spent)
		}
		if paths, err := filepath.Glob(filepath.Join(l.Dir, "*.json")); err != nil || len(paths) != 2 {
			t.Errorf("%s: %d answers are recorded, %v", c.name, len(paths), err)
		}
	}
}

func TestCMP011_Prices(t *testing.T) {
	for model, p := range prices {
		if got, err := PriceOf(model); err != nil || !reflect.DeepEqual(got, p) || p.Input <= 0 || p.Output <= 0 || p.MaxInput <= 0 {
			t.Errorf("%s: got %+v and %v", model, got, err)
		}
	}
	for _, model := range []string{"anthropic/claude-opus-5", "claude-opus-5-6", "openai/gpt-6.2", "gpt-6.2-sol", "our-llama/openai/gpt-6.2-sol", ""} {
		if _, err := PriceOf(model); !errors.Is(err, ErrNoPrice) {
			t.Errorf("%q: got %v", model, err)
		}
	}
	if got := prices["openai/gpt-6.2-sol"].of(providers.Usage{InputTokens: 100_000, OutputTokens: 20_000}); math.Abs(got-0.45) > 1e-9 {
		t.Errorf("got $%v", got)
	}
}
