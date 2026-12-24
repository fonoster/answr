package nlu

import (
	"encoding/json/v2"
	"os"
	"testing"

	"github.com/fonoster/answr/spec"
)

// Processors round differently, so these are the rules for what a system may answer that the reference doesn't.

type candidate struct {
	Intent     string  `json:"intent"`
	Confidence float64 `json:"confidence"`
}

type agreement string

const (
	same     agreement = "same"
	tied     agreement = "tied"   // it is the second of two that the reference can't tell apart
	unsure   agreement = "unsure" // another one, where the reference has no intent it is sure of
	disagree agreement = "disagree"
)

func isTied(first, second candidate) bool {
	return first.Confidence-second.Confidence < 2*confidenceTolerance
}

func agree(got string, first, second candidate) agreement {
	switch {
	case got == first.Intent:
		return same
	case got == second.Intent && isTied(first, second):
		return tied
	case first.Confidence < 0.45:
		return unsure
	}
	return disagree
}

// costOf is what a pair of thresholds costs, by the rule of the "thresholds" cases.
func costOf(rows []checked, minConfidence, minSimilarity float64) int {
	cost := 0
	for _, row := range rows {
		switch row.best.decide(minConfidence, minSimilarity) {
		case row.want:
		case spec.OffMap:
			cost++
		default:
			cost += 3
		}
	}
	return cost
}

// readSecond gives the second intent of each row of the reference, which reference.json doesn't have.
func readSecond(t *testing.T) []candidate {
	t.Helper()
	data, err := os.ReadFile("testdata/reference-second.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Rows []struct {
			Clean     string `json:"clean"`
			candidate `json:",inline"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(data, &file, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	first := readReference(t).Rows
	if len(file.Rows) != len(first) {
		t.Fatalf("got %d rows, and the reference has %d", len(file.Rows), len(first))
	}
	var second []candidate
	for i, row := range file.Rows {
		if row.Clean != first[i].Clean || row.Intent == first[i].Intent || row.Confidence > first[i].Confidence {
			t.Fatalf("row %d doesn't go with the reference: %+v", i, row)
		}
		second = append(second, row.candidate)
	}
	return second
}

func TestAgree(t *testing.T) {
	for _, c := range []struct {
		name          string
		got           string
		first, second float64
		want          agreement
	}{
		{"the same intent", "a", 0.9, 0.05, same},
		{"the second of two nearly tied", "b", 0.48, 0.47, tied},
		{"a third one when two are nearly tied", "c", 0.48, 0.47, disagree},
		{"the second, too far behind", "b", 0.48, 0.45, disagree},
		{"the second, too far behind, and unsure", "b", 0.44, 0.40, unsure},
		{"a third one, and unsure", "c", 0.30, 0.29, unsure},
		{"at the limit of being sure", "c", 0.45, 0.20, disagree},
	} {
		if got := agree(c.got, candidate{"a", c.first}, candidate{"b", c.second}); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestCostOf(t *testing.T) {
	rows := referenceChecks(t)
	for _, c := range []struct {
		minConfidence, minSimilarity float64
		want                         int
	}{{0.45, 0.55, 100}, {0.45, 0.60, 100}, {0.55, 0.55, 102}} {
		if got := costOf(rows, c.minConfidence, c.minSimilarity); got != c.want {
			t.Errorf("%v and %v: got %d, want %d", c.minConfidence, c.minSimilarity, got, c.want)
		}
	}
}

func TestTiedRowsOfTheReference(t *testing.T) {
	second, tied := readSecond(t), 0
	for i, row := range readReference(t).Rows {
		if isTied(candidate{row.Intent, row.Confidence}, second[i]) {
			t.Logf("%q: %s %.5f, %s %.5f", row.Text, row.Intent, row.Confidence, second[i].Intent, second[i].Confidence)
			tied++
		}
	}
	if tied > 10 {
		t.Errorf("%d rows are nearly tied, and the limit is 10", tied)
	}
}
