package speech

import (
	"testing"
	"testing/synctest"
	"time"
)

// The live LLM has until the end of what the agent says meanwhile, and at least 2.5 seconds.
func TestLimitLive(t *testing.T) {
	for name, c := range map[string]struct {
		speaks bool
		sent   time.Duration // when the last of the sound is there
		end    int64         // when it has played, in ms
		want   time.Duration
	}{
		"nothing is said":              {want: 2500 * time.Millisecond},
		"a long start":                 {speaks: true, sent: time.Second, end: 4000, want: 4 * time.Second},
		"a short start":                {speaks: true, sent: time.Second / 2, end: 900, want: 2500 * time.Millisecond},
		"a voice slower than the wait": {speaks: true, sent: 3 * time.Second, end: 3500, want: 3500 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				call := &Call{began: time.Now()}
				if c.speaks {
					call.meanwhile = &meanwhile{sent: make(chan struct{})}
					time.AfterFunc(c.sent, func() {
						call.meanwhile.end = c.end
						close(call.meanwhile.sent)
					})
				}
				ctx, cancel := call.limitLive(t.Context())
				defer cancel()
				<-ctx.Done()
				if got := time.Since(call.began); got != c.want {
					t.Errorf("it had %s, want %s", got, c.want)
				}
			})
		})
	}
}
