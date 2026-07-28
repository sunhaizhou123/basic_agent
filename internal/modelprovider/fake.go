package modelprovider

import (
	"context"
	"fmt"
	"io"
	"sync"
)

// FakeStep is one deterministic FakeProvider result. Wait can gate the result;
// canceling the request while gated returns a canceled ProviderError. Started
// is notified after the request is captured and before waiting.
type FakeStep struct {
	Response *Response
	Chunks   []*Response
	Err      error
	Wait     <-chan struct{}
	Started  chan<- struct{}
}

// FakeProvider is a concurrency-safe scripted provider for runtime tests. Every
// invocation consumes exactly one step and captures an isolated request copy.
type FakeProvider struct {
	mu       sync.Mutex
	steps    []FakeStep
	next     int
	requests []Request
}

var _ Provider = (*FakeProvider)(nil)

func NewFakeProvider(steps ...FakeStep) *FakeProvider {
	copied := make([]FakeStep, len(steps))
	for i := range steps {
		copied[i] = cloneFakeStep(steps[i])
	}
	return &FakeProvider{steps: copied}
}

func (f *FakeProvider) Generate(ctx context.Context, request Request) (*Response, error) {
	step, err := f.takeStep(ctx, request)
	if err != nil {
		return nil, err
	}
	if err := waitForFakeStep(ctx, step); err != nil {
		return nil, err
	}
	if step.Err != nil {
		return nil, normalizeError("fake", "generate", step.Err)
	}
	if step.Response == nil {
		return nil, newBoundaryError(
			ErrorCodeInvalidResponse,
			"fake",
			"generate",
			"script step has no response",
			nil,
		)
	}
	return cloneResponse(step.Response), nil
}

func (f *FakeProvider) Stream(ctx context.Context, request Request) (Stream, error) {
	step, err := f.takeStep(ctx, request)
	if err != nil {
		return nil, err
	}
	if err := waitForFakeStep(ctx, step); err != nil {
		return nil, err
	}
	if step.Err != nil {
		return nil, normalizeError("fake", "stream", step.Err)
	}

	chunks := step.Chunks
	if chunks == nil && step.Response != nil {
		chunks = []*Response{step.Response}
	}
	if chunks == nil {
		return nil, newBoundaryError(
			ErrorCodeInvalidResponse,
			"fake",
			"stream",
			"script step has no response chunks",
			nil,
		)
	}
	copied := make([]*Response, len(chunks))
	for i := range chunks {
		if chunks[i] == nil {
			return nil, newBoundaryError(
				ErrorCodeInvalidResponse,
				"fake",
				"stream",
				fmt.Sprintf("script chunk %d is nil", i),
				nil,
			)
		}
		copied[i] = cloneResponse(chunks[i])
	}
	return &fakeStream{ctx: ctx, chunks: copied}, nil
}

// Requests returns deep-enough isolated copies for assertions: messages, tool
// calls, raw JSON, options, schemas, and metadata maps cannot mutate captures.
func (f *FakeProvider) Requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()

	output := make([]Request, len(f.requests))
	for i := range f.requests {
		output[i] = cloneRequest(f.requests[i])
	}
	return output
}

func (f *FakeProvider) CallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *FakeProvider) RemainingSteps() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.steps) - f.next
}

func (f *FakeProvider) takeStep(ctx context.Context, request Request) (FakeStep, error) {
	if err := ctx.Err(); err != nil {
		return FakeStep{}, normalizeError("fake", "invoke", err)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, cloneRequest(request))
	if f.next >= len(f.steps) {
		return FakeStep{}, newBoundaryError(
			ErrorCodeScriptExhausted,
			"fake",
			"invoke",
			"no scripted response remains",
			nil,
		)
	}
	step := cloneFakeStep(f.steps[f.next])
	f.next++
	return step, nil
}

func cloneFakeStep(input FakeStep) FakeStep {
	output := input
	output.Response = cloneResponse(input.Response)
	if input.Chunks != nil {
		output.Chunks = make([]*Response, len(input.Chunks))
		for i := range input.Chunks {
			output.Chunks[i] = cloneResponse(input.Chunks[i])
		}
	}
	return output
}

func waitForFakeStep(ctx context.Context, step FakeStep) error {
	if step.Started != nil {
		select {
		case step.Started <- struct{}{}:
		default:
		}
	}
	if step.Wait == nil {
		if err := ctx.Err(); err != nil {
			return normalizeError("fake", "wait", err)
		}
		return nil
	}
	select {
	case <-step.Wait:
		return nil
	case <-ctx.Done():
		return normalizeError("fake", "wait", ctx.Err())
	}
}

type fakeStream struct {
	mu     sync.Mutex
	ctx    context.Context
	chunks []*Response
	next   int
	closed bool
}

func (s *fakeStream) Recv() (*Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil, io.EOF
	}
	if err := s.ctx.Err(); err != nil {
		return nil, normalizeError("fake", "stream.receive", err)
	}
	if s.next >= len(s.chunks) {
		return nil, io.EOF
	}
	response := cloneResponse(s.chunks[s.next])
	s.next++
	return response, nil
}

func (s *fakeStream) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
}
