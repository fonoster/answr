package fake

import (
	"reflect"
	"testing"

	"github.com/fonoster/answr/providers"
)

func TestRecognizer(t *testing.T) {
	p := start(t)
	p.STT.Set(Behavior[Heard]{Script: []Heard{
		{AtMs: 100, Text: "Friday", Final: new(false)},
		{AtMs: 200, Text: "Friday at nine", Words: []Word{{Text: "Friday", EndMs: 90}, {Text: "at nine", Confidence: 0.5, StartMs: 120, EndMs: 200}}},
		{AtMs: 300, Text: "por favor", Language: "es-ES", OnFinalize: true},
		{AtMs: 600, Text: "thanks"},
	}})
	listen := func() providers.Stream {
		s, err := p.STT.Listen(t.Context(), providers.Listen{Model: "nova", Language: "en-US", Rate: 8000})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := listen()
	st := s.(*stream)
	write := func(ms int) {
		if err := s.Write(make([]byte, ms*16)); err != nil {
			t.Fatal(err)
		}
	}
	finalize := func() {
		if err := s.Finalize(); err != nil {
			t.Fatal(err)
		}
	}
	left := func(want int) {
		t.Helper()
		st.mu.Lock()
		defer st.mu.Unlock()
		if len(st.script) != want {
			t.Errorf("%d entries are still to be heard, want %d", len(st.script), want)
		}
	}
	hears := func(want providers.Transcript) {
		t.Helper()
		if got := <-s.Transcripts(); !reflect.DeepEqual(got, want) {
			t.Errorf("got  %+v\nwant %+v", got, want)
		}
	}

	write(99)
	finalize()
	left(4)
	write(1)
	hears(providers.Transcript{Text: "Friday", Language: "en-US", Confidence: 0.9, EndMs: 100, HeardMs: 100})
	write(199)
	hears(providers.Transcript{Text: "Friday at nine", Final: true, Language: "en-US", Confidence: 0.9, EndMs: 200, HeardMs: 200, Words: []providers.Word{
		{Text: "Friday", Confidence: 0.9, EndMs: 90}, {Text: "at nine", Confidence: 0.5, StartMs: 120, EndMs: 200},
	}})
	finalize() // at 299 ms, too early
	left(2)
	write(201) // enough audio, but nobody asked
	left(2)
	finalize()
	hears(providers.Transcript{Text: "por favor", Final: true, Language: "es-ES", Confidence: 0.9, StartMs: 200, EndMs: 500, HeardMs: 500})
	write(100)
	hears(providers.Transcript{Text: "thanks", Final: true, Language: "en-US", Confidence: 0.9, StartMs: 500, EndMs: 600, HeardMs: 600})
	left(0)

	if err := s.Close(); err != nil {
		t.Error(err)
	}
	if got, ok := <-s.Transcripts(); ok {
		t.Errorf("heard %+v after Close", got)
	}
	if err := s.Err(); err != nil {
		t.Errorf("Err after Close is %v", err)
	}
	if err := s.Write(make([]byte, 16)); err == nil {
		t.Error("a closed stream took audio")
	}
	wantJSON(t, string(p.STT.Requests()[0].Body), `{"model": "nova", "language": "en-US", "rate": 8000}`)

	// Another stream hears the script from its start.
	s = listen()
	defer s.Close()
	write(100)
	hears(providers.Transcript{Text: "Friday", Language: "en-US", Confidence: 0.9, EndMs: 100, HeardMs: 100})
}
