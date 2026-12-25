package onnx

import (
	"strings"
	"testing"
	"time"
)

func TestMeter(t *testing.T) {
	start := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	m := &meter{what: "1/3 the matching model", size: 235_000_000, start: start}
	const name = "1/3 the matching model   "
	done := int64(0)
	for _, c := range []struct {
		from, to float64 // seconds
		speed    int64   // bytes per second
		want     string  // at the end
	}{
		{0, 0, 0, "[>         ]    0 of 235 MB  waiting"},
		{0.5, 4, 0, "[>         ]    0 of 235 MB  waiting"},
		{4.5, 5, 2_000_000, "[>         ]    2 of 235 MB"}, // too early for a speed
		{5.5, 14, 2_000_000, "[>         ]   20 of 235 MB  2.0 MB/s  2 min left"},
		{14.5, 24, 10_000_000, "[=====>    ]  120 of 235 MB  10.0 MB/s  12 s left"}, // the old speed is forgotten
		{24.5, 26.5, 0, "[=====>    ]  120 of 235 MB  5.0 MB/s  23 s left"},
		{27, 40, 0, "[=====>    ]  120 of 235 MB  waiting"},
		{40.5, 50, 20_000, "[=====>    ]  120 of 235 MB  20 KB/s  96 min left"},
	} {
		got := ""
		for at := c.from; at <= c.to; at += 0.5 {
			done += c.speed / 2
			got = m.line(start.Add(time.Duration(at*float64(time.Second))), done)
		}
		if got != name+c.want {
			t.Errorf("at %v s: got %q, want %q", c.to, got, name+c.want)
		}
	}
	stalled := &meter{what: name, size: 100, start: start}
	for i := range int64(6) { // one byte, and no more for less than it takes to be waiting
		if got := stalled.line(start.Add(time.Duration(i)*refresh), 1); strings.Contains(got, "left") {
			t.Errorf("without a speed: got %q", got)
		}
	}
	if got, want := m.finished(start.Add(130*time.Second)), name+"[==========]  235 MB in 2 min"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestMeterFits(t *testing.T) {
	start := time.Now()
	for _, speed := range []int64{1, 1_000, 999_400, 99_900_000} {
		m := &meter{what: "3/3 ONNX Runtime 1.32.0", size: 990_000_000, start: start}
		for i := range int64(12) {
			line := m.line(start.Add(time.Duration(i)*refresh), 1+i*speed/2)
			if len(line) > 79 || i > 6 && !strings.HasSuffix(line, " left") {
				t.Errorf("%d columns: %q", len(line), line)
			}
		}
	}
}
