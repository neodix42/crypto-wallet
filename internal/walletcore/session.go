package walletcore

import (
	"encoding/json"
	"io"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"localwallet/internal/chains"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/signer"
	"localwallet/internal/strictjson"
	"localwallet/internal/supervisor"
)

// IntentsClient is the coordinator's public read/quote provider dependency.
type IntentsClient = intentsAPI

// Services supplies trusted Go dependencies, never renderer, CLI, environment
// or wallet-file configuration. Zero values retain production adapters, clock,
// endpoint and the fixed provider signature key.
type Services struct {
	Adapters           []model.Adapter
	NewIntents         func() IntentsClient
	VerifyIntentsQuote func([]byte) (oneclick.QuoteResponse, error)
	Now                func() time.Time
}

// Session embeds the real coordinator behind its typed in-process backend.
// Signing remains in the separate supervisor-managed private signer process.
type Session struct {
	core       *core
	calls      sync.Mutex
	mu         sync.Mutex
	onPrompt   func(json.RawMessage) error
	closed     bool
	reader     *io.PipeReader
	writer     *io.PipeWriter
	closeOnce  sync.Once
	counter    atomic.Uint64
	generation atomic.Uint64
	id         string
}

func NewSession(child *supervisor.Child, services Services) *Session {
	adapters := services.Adapters
	if adapters == nil {
		adapters = chains.All()
	}
	r, w := io.Pipe()
	c := &core{child: child, adapters: append([]model.Adapter(nil), adapters...), last: time.Now(), newIntents: services.NewIntents, verifyIntents: services.VerifyIntentsQuote, intentsNow: services.Now}
	s := &Session{core: c, reader: r, writer: w, id: signer.ID()}
	s.generation.Store(1)
	c.publicChannel = &ipc.Channel{W: w}
	child.OnPrompt, child.OnActivity = c.relayPrompt, c.nativeActivity
	go func() {
		channel := ipc.Channel{R: r}
		for {
			m, err := channel.Read()
			if err != nil {
				return
			}
			if m.Method != "prompt" {
				clear(m.Body)
				continue
			}
			s.mu.Lock()
			hook := s.onPrompt
			s.mu.Unlock()
			if hook == nil || hook(m.Body) != nil {
				clear(m.Body)
				s.Kill()
				continue
			}
			clear(m.Body)
		}
	}()
	return s
}

func (s *Session) SetOnPrompt(hook func(json.RawMessage) error) {
	s.mu.Lock()
	s.onPrompt = hook
	s.mu.Unlock()
}
func (s *Session) Generation() uint64 {
	return s.generation.Load()
}
func (s *Session) Call(method string, body, out any) error {
	return s.CallAt(s.Generation(), method, body, out)
}
func (s *Session) CallAt(generation uint64, method string, body, out any) error {
	s.calls.Lock()
	defer s.calls.Unlock()
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed || generation == 0 || generation != s.Generation() {
		return ipc.NewRequestError("REQUEST_CANCELLED")
	}
	raw, err := json.Marshal(body)
	if err != nil || len(raw) > ipc.MaxFrame || !objectBody(raw) || method == "" || len(method) > 64 || (method == "lock" || method == "activity") && strictjson.Decode(raw, &struct{}{}) != nil {
		return ipc.NewRequestError("INVALID_ARGUMENT")
	}
	defer clear(raw)
	s.core.mu.Lock()
	epoch := s.core.epoch
	s.core.mu.Unlock()
	if generation != s.Generation() {
		return ipc.NewRequestError("REQUEST_CANCELLED")
	}
	var result any
	switch method {
	case "lock":
		s.core.lock()
		result = map[string]bool{"locked": true}
	case "activity":
		s.core.activity()
	default:
		result, err = s.core.handleAt(ipc.Message{Version: 1, ID: strconv.FormatUint(s.counter.Add(1), 10), Session: s.id, Method: method, Body: raw}, epoch)
	}
	if err != nil {
		return ipc.NewRequestError(publicRequestErrorCode(err))
	}
	encoded, err := publicJSON(result)
	if err != nil || len(encoded) > ipc.MaxFrame {
		return ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
	}
	if out != nil && json.Unmarshal(encoded, out) != nil {
		return ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
	}
	return nil
}
func (s *Session) ReplyPrompt(raw json.RawMessage) error {
	c := s.core
	c.mu.Lock()
	id, session := c.requestID, c.requestSession
	c.mu.Unlock()
	return c.replyPrompt(ipc.Message{Version: 1, ID: id, Session: session, Method: "promptReply", Body: raw})
}
func (s *Session) SendActivity() error { s.core.activity(); return nil }
func (s *Session) Kill() {
	s.generation.Add(1)
	s.core.lock()
}
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.onPrompt = nil
		s.mu.Unlock()
		s.Kill()
		s.reader.Close()
		s.writer.Close()
	})
}
