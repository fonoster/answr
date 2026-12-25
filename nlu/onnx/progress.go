package onnx

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// tenths prints each tenth of a download, for a log.
type tenths struct {
	out        io.Writer
	size, done int64
	printed    int64
}

func (p *tenths) Write(data []byte) (int, error) {
	p.done += int64(len(data))
	for p.printed < 10 && p.done*10 >= p.size*(p.printed+1) {
		p.printed++
		fmt.Fprintf(p.out, " %d%%", p.printed*10)
	}
	return len(data), nil
}

const (
	refresh   = 500 * time.Millisecond
	recent    = 5 * time.Second // what the speed is taken from
	quiet     = 3 * time.Second // without a byte, it is waiting
	estimates = 2 * time.Second // it takes this long to know a speed
	bar       = 10
)

// meter is the line of a download in a terminal. No line has more than 79 columns, so it never wraps in one of 80.
type meter struct {
	what  string
	size  int64
	start time.Time
	seen  []sample // from the first byte on, and only the recent ones
	moved time.Time
}

type sample struct {
	at   time.Time
	done int64
}

// line is what to show when done bytes are there.
func (m *meter) line(now time.Time, done int64) string {
	if done > 0 && (len(m.seen) == 0 || done > m.seen[len(m.seen)-1].done) {
		m.moved = now
	}
	if done > 0 {
		m.seen = append(m.seen, sample{now, done})
	}
	for len(m.seen) > 1 && now.Sub(m.seen[1].at) >= recent {
		m.seen = m.seen[1:]
	}
	full := int(min(done, m.size) * bar / m.size)
	drawn := strings.Repeat("=", full)
	if full < bar {
		drawn += ">" + strings.Repeat(" ", bar-full-1)
	}
	line := fmt.Sprintf("%-23s  [%s]  %3d of %d MB", m.what, drawn, megabytes(done), max(1, megabytes(m.size)))
	if len(m.seen) == 0 || now.Sub(m.moved) >= quiet {
		return line + "  waiting"
	}
	took := now.Sub(m.seen[0].at)
	if took < estimates {
		return line
	}
	speed := float64(done-m.seen[0].done) / took.Seconds()
	if speed == 0 {
		return line
	}
	left := time.Duration(float64(m.size-done) / speed * float64(time.Second))
	return line + "  " + perSecond(speed) + "  " + roughly(left) + " left"
}

func (m *meter) finished(now time.Time) string {
	return fmt.Sprintf("%-23s  [%s]  %d MB in %s", m.what, strings.Repeat("=", bar), max(1, megabytes(m.size)), roughly(now.Sub(m.start)))
}

func perSecond(speed float64) string {
	if speed < 1e6 {
		return fmt.Sprintf("%.0f KB/s", speed/1e3)
	}
	return fmt.Sprintf("%.1f MB/s", speed/1e6)
}

func roughly(d time.Duration) string {
	switch {
	case d < 59500*time.Millisecond:
		return fmt.Sprintf("%.0f s", max(1, d.Seconds()))
	case d < 99*time.Minute:
		return fmt.Sprintf("%.0f min", d.Minutes())
	}
	return fmt.Sprintf("%.0f h", min(999, d.Hours()))
}

// show draws the line in a terminal until stop is called, which says whether the whole file came. have bytes are there before.
func (m *meter) show(out io.Writer, have int64) (count io.Writer, stop func(whole bool)) {
	m.start = time.Now()
	var done counter
	done.Store(have)
	draw := func(line string) { fmt.Fprintf(out, "\r%-79s", line) }
	draw(m.line(m.start, have))
	quit, over := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(over)
		tick := time.NewTicker(refresh)
		defer tick.Stop()
		for {
			select {
			case <-quit:
				return
			case now := <-tick.C:
				draw(m.line(now, done.Load()))
			}
		}
	}()
	return &done, func(whole bool) {
		close(quit)
		<-over
		if whole {
			draw(m.finished(time.Now()))
		}
		fmt.Fprintln(out)
	}
}

type counter struct{ atomic.Int64 }

func (c *counter) Write(data []byte) (int, error) {
	c.Add(int64(len(data)))
	return len(data), nil
}

func isTerminal(out io.Writer) bool {
	f, ok := out.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&fs.ModeCharDevice != 0
}
