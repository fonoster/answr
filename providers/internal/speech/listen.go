package speech

import (
	"cmp"
	"context"
	"errors"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/fonoster/answr/providers"
)

const maxMessage = 1 << 20

// Hearing is what one provider needs to hear a caller over a WebSocket.
type Hearing struct {
	Request                    // to open it
	Rate                   int // samples per second
	ChunkMs                int // how much audio goes in a message
	PingEvery, PongTimeout time.Duration
	Audio                  func(pcm []byte) Message
	Finalize               []Message // after the audio that was left
	Silence                bool      // send some when no audio came between two pings, for a provider that doesn't count pings
	// Receive reads a message. heardMs is how much audio was written by then. t is nil when it has nothing new, id is that of the
	// request or "", and fail has only a Kind and a Message.
	Receive func(data []byte, heardMs int) (t *providers.Transcript, id string, fail *providers.Error)
}

// Message is one of a WebSocket.
type Message struct {
	Kind websocket.MessageType
	Data []byte
}

// Listen opens a stream. ctx covers all of it.
func (p *Provider) Listen(ctx context.Context, h Hearing) (providers.Stream, error) {
	s := &stream{
		Hearing: h, from: p, chunk: h.Rate * h.ChunkMs / 1000 * 2,
		wake: make(chan struct{}, 1), dead: make(chan struct{}), transcripts: make(chan providers.Transcript),
	}
	s.ctx, s.cancel = context.WithCancel(ctx)
	var err error
	if s.conn, err = p.Dial(s.ctx, h.Request); err != nil {
		s.cancel()
		return nil, err
	}
	s.conn.SetReadLimit(maxMessage)
	go s.read()
	go s.deliver()
	go s.ping()
	return s, nil
}

type stream struct {
	Hearing
	from        *Provider
	conn        *websocket.Conn
	ctx         context.Context // the life of the stream
	cancel      context.CancelFunc
	chunk       int // bytes in a message of audio
	wake        chan struct{}
	dead        chan struct{} // closed when the stream ends
	transcripts chan providers.Transcript

	writing sync.Mutex
	audio   []byte // less than a chunk, for the next message
	busy    bool   // audio was sent since the last ping

	mu        sync.Mutex
	written   int // bytes
	requestID string
	pinging   context.Context // of the last ping, or nil
	queue     []providers.Transcript
	ended     bool
	err       error
}

// Write sends the audio in chunks. What is left waits for more, or for Finalize.
func (s *stream) Write(pcm []byte) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	if err := s.over(); err != nil {
		return err
	}
	s.mu.Lock()
	s.written += len(pcm)
	s.mu.Unlock()
	s.audio = append(s.audio, pcm...)
	sent := 0
	defer func() { s.audio = append(s.audio[:0], s.audio[sent:]...) }()
	for ; len(s.audio)-sent >= s.chunk; sent += s.chunk {
		s.busy = true
		if err := s.send(s.ctx, s.Audio(s.audio[sent:sent+s.chunk])); err != nil {
			return err
		}
	}
	return nil
}

// Finalize ends the caller's turn. A final transcript comes only if words of the turn were heard.
func (s *stream) Finalize() error {
	s.writing.Lock()
	defer s.writing.Unlock()
	if err := s.over(); err != nil {
		return err
	}
	if whole := len(s.audio) &^ 1; whole > 0 { // half a sample waits for its other half
		if err := s.send(s.ctx, s.Audio(s.audio[:whole])); err != nil {
			return err
		}
		s.audio = append(s.audio[:0], s.audio[whole:]...)
	}
	for _, m := range s.Hearing.Finalize {
		if err := s.send(s.ctx, m); err != nil {
			return err
		}
	}
	return nil
}

func (s *stream) send(ctx context.Context, m Message) error {
	if err := s.conn.Write(ctx, m.Kind, m.Data); err != nil {
		return cmp.Or(s.over(), s.unanswered(err))
	}
	return nil
}

// over is why nothing more can be sent, or nil.
func (s *stream) over() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		return nil
	}
	return cmp.Or(s.err, errors.New(s.from.name+": the stream is closed"))
}

func (s *stream) Transcripts() <-chan providers.Transcript { return s.transcripts }

func (s *stream) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Close asks for no last transcripts, since nobody receives those.
func (s *stream) Close() error {
	s.end(nil)
	s.cancel()
	return nil
}

// end keeps the first reason.
func (s *stream) end(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		s.ended, s.err = true, err
		close(s.dead)
	}
}

func (s *stream) read() {
	defer s.conn.CloseNow()
	for {
		_, data, err := s.conn.Read(s.ctx)
		if err != nil {
			s.end(s.unanswered(err))
			return
		}
		if err := s.receive(data); err != nil {
			s.end(err)
			return
		}
	}
}

func (s *stream) receive(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, id, fail := s.Receive(data, int(int64(s.written)*1000/int64(2*s.Rate)))
	s.requestID = cmp.Or(s.requestID, s.from.HideKey(id))
	if fail != nil {
		fail.Provider, fail.RequestID, fail.Message = s.from.name, s.requestID, s.from.HideKey(fail.Message)
		if fail.Kind == providers.KindAuth {
			fail.Message = ""
		}
		return fail
	}
	if t == nil || s.ended {
		return nil
	}
	if last := len(s.queue) - 1; last >= 0 && !s.queue[last].Final {
		s.queue[last] = *t // it corrects one that nobody received yet
	} else {
		s.queue = append(s.queue, *t)
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return nil
}

// ping keeps the connection open, and notices one that hangs.
func (s *stream) ping() {
	tick := time.NewTicker(s.PingEvery)
	defer tick.Stop()
	for {
		select {
		case <-s.dead:
			return
		case <-tick.C:
		}
		ctx, cancel := context.WithTimeout(s.ctx, s.PongTimeout)
		s.mu.Lock()
		s.pinging = ctx
		s.mu.Unlock()
		err := s.conn.Ping(ctx)
		if err == nil {
			err = s.fillSilence(ctx)
		}
		cancel()
		if err != nil {
			s.end(s.unanswered(err))
			s.conn.CloseNow() // so that a Write or a Read that hangs returns
			return
		}
	}
}

// fillSilence doesn't wait for a Write, which is audio enough. What it sends isn't audio of the caller, so no time counts it.
func (s *stream) fillSilence(ctx context.Context) error {
	if !s.Silence || !s.writing.TryLock() {
		return nil
	}
	defer s.writing.Unlock()
	if s.busy {
		s.busy = false
		return nil
	}
	m := s.Audio(make([]byte, s.chunk))
	return s.conn.Write(ctx, m.Kind, m.Data)
}

func (s *stream) unanswered(err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A ping without an answer closes the connection, and a Read or a Write can see that first.
	hangs := s.pinging != nil && errors.Is(s.pinging.Err(), context.DeadlineExceeded)
	if hangs || errors.Is(err, context.DeadlineExceeded) {
		err = context.DeadlineExceeded // the library's own error for it isn't a timeout to net.Error
	}
	return s.from.Unanswered(s.ctx, err, s.requestID)
}

// deliver sends the transcripts, so that a slow reader never holds up the connection.
func (s *stream) deliver() {
	defer s.cancel()
	defer close(s.transcripts)
	for {
		s.mu.Lock()
		queue, ended := s.queue, s.ended
		s.queue = nil
		s.mu.Unlock()
		for _, t := range queue {
			select {
			case s.transcripts <- t:
			case <-s.ctx.Done():
				s.end(s.unanswered(s.ctx.Err()))
				return
			}
		}
		if ended {
			return
		}
		select {
		case <-s.wake:
		case <-s.dead:
		case <-s.ctx.Done():
			s.end(s.unanswered(s.ctx.Err()))
			return
		}
	}
}
