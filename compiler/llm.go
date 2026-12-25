package compiler

import (
	"context"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/fonoster/answr/internal/files"
	"github.com/fonoster/answr/providers"
)

// maxTokens is for one answer, what the model thinks included.
const maxTokens = 64000

// maxRepairs is how often the LLM may mend an answer.
const maxRepairs = 4

// ErrStillWrong says that the LLM couldn't write something that works.
var ErrStillWrong = errors.New("the answer of the LLM is still wrong after")

// ErrNotRecorded says that a step needs an answer of the LLM, and there is none to ask.
var ErrNotRecorded = errors.New("no recorded answer fits")

// LLM answers the steps of a build. Each answer is recorded in Dir, one file for each step, and asked for again only when
// the agent file, a prompt or the model has changed.
type LLM struct {
	Model string        // provider/model, as in the agent file
	Ask   providers.LLM // nil for the recorded answers only
	Dir   string

	Price   Price   // of Model. The zero one is free
	MaxCost float64 // in dollars, for all the requests together

	Asked int // how many answers weren't recorded
	Used  providers.Usage
	Spent float64 // in dollars, at the most
}

// record is a file of LLM.Dir.
type record struct {
	Input  string         `json:"input"` // the digest of the model and the request
	Answer jsontext.Value `json:"answer"`
}

// answer asks until check finds nothing wrong, and gives the LLM what it found. Wrong answers are recorded too, so the same
// build can be made again. When all that is recorded is wrong, it asks from the start again, once.
func (l *LLM) answer(ctx context.Context, step, system, question string, check func(jsontext.Value) error) error {
	before := l.Asked
	err := l.repaired(ctx, step, system, question, false, check)
	if !errors.Is(err, ErrStillWrong) || l.Asked > before {
		return err
	}
	if l.Ask != nil {
		return l.repaired(ctx, step, system, question, true, check)
	}
	names := []string{step + ".json"}
	for n := range maxRepairs {
		names = append(names, repair(step, n+1)+".json")
	}
	return fmt.Errorf("%w\nThese answers are recorded, so it ends like this each time. To ask for new ones, delete these files of %s: %s",
		err, l.Dir, strings.Join(names, ", "))
}

func repair(step string, n int) string { return fmt.Sprintf("%s.repair.%d", step, n) }

// repaired is one round of answer. A fresh one takes nothing that is recorded.
func (l *LLM) repaired(ctx context.Context, step, system, question string, fresh bool, check func(jsontext.Value) error) error {
	name, asked := step, question
	for n := 1; ; n++ {
		answer, err := l.one(ctx, name, system, asked, fresh)
		if err != nil {
			return err
		}
		var wrong error
		if answer.Kind() != '{' {
			wrong = errors.New("the answer isn't one JSON object")
		} else if wrong = check(answer); wrong == nil {
			return nil
		}
		if n > maxRepairs {
			return fmt.Errorf("%w %d repairs:\n%w", ErrStillWrong, maxRepairs, wrong)
		}
		name = repair(step, n)
		asked = fmt.Sprintf("%s\nYour last answer:\n%s\n\nThese are its problems. Mend them, keep the rest as it is, and give the whole answer again:\n%v\n",
			question, answer, wrong)
	}
}

// one gives the answer to one question. It is a JSON string when the LLM wrote no JSON object.
func (l *LLM) one(ctx context.Context, step, system, question string, fresh bool) (jsontext.Value, error) {
	input := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(l.Model+"\n"+system+"\n"+question)))
	path := filepath.Join(l.Dir, step+".json")
	old, err := readRecord(path)
	if err != nil {
		return nil, err
	}
	if old != nil && old.Input == input && !fresh {
		return old.Answer, nil
	}
	if l.Ask == nil {
		if old == nil {
			return nil, fmt.Errorf("%w: %s isn't there, or it is only half a file", ErrNotRecorded, path)
		}
		return nil, fmt.Errorf("%w: the agent file, a prompt or the model has changed since %s", ErrNotRecorded, path)
	}

	request := providers.Request{System: system, Messages: []providers.Message{{Text: question}}, MaxTokens: maxTokens}
	cost, err := l.allow(step, request)
	if err != nil {
		return nil, err
	}
	if err := files.CanWrite(l.Dir); err != nil {
		return nil, fmt.Errorf("the answer couldn't be recorded, so it wasn't asked for: %w", err)
	}
	l.Asked++
	got, err := l.Ask.Complete(ctx, request)
	l.spend(cost, got.Usage, err)
	if err != nil {
		return nil, err
	}
	answer := objectIn(got.Text)
	if answer == nil {
		if answer, err = json.Marshal(got.Text, jsontext.AllowInvalidUTF8(true)); err != nil {
			return nil, err
		}
	}
	return written(path, record{input, answer})
}

// objectIn finds the JSON object of an answer. Some models put it between other words.
func objectIn(text string) jsontext.Value {
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return nil
	}
	object := jsontext.Value(text[start : end+1])
	if !object.IsValid() {
		return nil
	}
	return object
}

// readRecord gives nil when there is no file, or half of one.
func readRecord(path string) (*record, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	if !jsontext.Value(data).IsValid() {
		return nil, nil
	}
	r := new(record)
	if err := json.Unmarshal(data, r, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

// written gives the answer as readRecord will, so that a repair is the same question in the next build.
func written(path string, r record) (jsontext.Value, error) {
	data, err := write(r)
	if err != nil {
		return nil, err
	}
	if err := files.Replace(path, data); err != nil {
		return nil, err
	}
	again, err := readRecord(path)
	if err != nil {
		return nil, err
	}
	return again.Answer, nil
}
