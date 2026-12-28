package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/wax0629/eri/pkg/core/model"
)

const (
	mdlFallbackPrimaryMaxRetries = 1
	mdlFallbackPrimaryBaseDelay  = 1 * time.Second
	mdlFallbackPrimaryMaxDelay   = 5 * time.Second
)

type mdlFallbackProvider struct {
	primary      model.Provider
	fallback     model.Provider
	fallbackSpec model.ModelSpec
	onFallback   func(primaryErr error)
}

var _ model.Provider = (*mdlFallbackProvider)(nil)

func mdlNewFallbackProvider(primary, fallback model.Provider, fallbackSpec model.ModelSpec) *mdlFallbackProvider {
	return &mdlFallbackProvider{
		primary:      primary,
		fallback:     fallback,
		fallbackSpec: fallbackSpec.Clone(),
	}
}

func (p *mdlFallbackProvider) Name() string {
	if p == nil || mdlIsNilProvider(p.primary) {
		return ""
	}
	return p.primary.Name()
}

func (p *mdlFallbackProvider) Stream(ctx context.Context, req *model.GenerateRequest) (<-chan model.StreamEvent, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if p == nil || mdlIsNilProvider(p.primary) {
		return nil, errors.New("agent: fallback provider has nil primary provider")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	reqSnapshot := mdlCloneGenerateRequest(req)
	primaryCtx, primaryCancel := context.WithCancel(ctx)
	inCh, err := p.primary.Stream(primaryCtx, mdlCloneGenerateRequest(reqSnapshot))
	if err != nil {
		primaryCancel()
		if ctx.Err() != nil || mdlIsNilProvider(p.fallback) {
			return nil, err
		}
		p.notifyFallback(err)
		fbCh, fbErr := p.openFallback(ctx, reqSnapshot)
		if fbErr != nil {
			return nil, p.combineError(err, fbErr)
		}
		return fbCh, nil
	}

	outCh := make(chan model.StreamEvent, 16)
	go p.forwardWithFallback(ctx, reqSnapshot, outCh, inCh, primaryCancel)
	return outCh, nil
}

func (p *mdlFallbackProvider) forwardWithFallback(
	ctx context.Context,
	reqSnapshot *model.GenerateRequest,
	outCh chan<- model.StreamEvent,
	inCh <-chan model.StreamEvent,
	primaryCancel context.CancelFunc,
) {
	defer close(outCh)
	defer primaryCancel()

	// Buffer leading Usage events until the first content/tool/done event arrives so a
	// pre-content failure can still switch cleanly to the fallback provider without leaking partial state.
	emittedContent := false
	var pendingUsage []model.StreamEvent

	for {
		var ev model.StreamEvent
		var ok bool
		select {
		case <-ctx.Done():
			return
		case ev, ok = <-inCh:
		}
		if !ok {
			if emittedContent || ctx.Err() != nil {
				return
			}
			primaryCancel()
			if mdlIsNilProvider(p.fallback) {
				mdlFlushEvents(ctx, outCh, pendingUsage)
				return
			}
			primaryErr := errors.New("stream closed before first response event")
			p.notifyFallback(primaryErr)
			p.runFallbackInto(ctx, reqSnapshot, outCh, primaryErr)
			return
		}

		if !emittedContent && ev.Type == model.StreamEventError {
			primaryCancel()
			if ctx.Err() != nil {
				return
			}
			if mdlIsNilProvider(p.fallback) {
				mdlFlushEvents(ctx, outCh, pendingUsage)
				mdlSendEvent(ctx, outCh, ev)
				return
			}
			primaryErr := ev.Err
			if primaryErr == nil {
				primaryErr = errors.New(ev.Error)
			}
			p.notifyFallback(primaryErr)
			p.runFallbackInto(ctx, reqSnapshot, outCh, primaryErr)
			return
		}

		if !emittedContent && ev.Type == model.StreamEventUsage {
			pendingUsage = append(pendingUsage, ev)
			continue
		}

		if !emittedContent {
			emittedContent = true
			if !mdlFlushEvents(ctx, outCh, pendingUsage) {
				return
			}
			pendingUsage = nil
		}
		if !mdlSendEvent(ctx, outCh, ev) {
			return
		}
	}
}

func (p *mdlFallbackProvider) runFallbackInto(
	ctx context.Context,
	reqSnapshot *model.GenerateRequest,
	outCh chan<- model.StreamEvent,
	primaryErr error,
) {
	fbCtx, fbCancel := context.WithCancel(ctx)
	defer fbCancel()

	fbCh, fbErr := p.openFallback(fbCtx, reqSnapshot)
	if fbErr != nil {
		if ctx.Err() == nil {
			combined := p.combineError(primaryErr, fbErr)
			mdlSendEvent(ctx, outCh, model.StreamEvent{
				Type:  model.StreamEventError,
				Error: combined.Error(),
				Err:   combined,
			})
		}
		return
	}

	for {
		var ev model.StreamEvent
		var ok bool
		select {
		case <-ctx.Done():
			return
		case ev, ok = <-fbCh:
		}
		if !ok {
			return
		}
		if !mdlSendEvent(ctx, outCh, ev) {
			return
		}
	}
}

func (p *mdlFallbackProvider) openFallback(ctx context.Context, req *model.GenerateRequest) (<-chan model.StreamEvent, error) {
	return p.fallback.Stream(ctx, mdlBuildFallbackRequest(req, p.fallbackSpec))
}

func (p *mdlFallbackProvider) notifyFallback(primaryErr error) {
	if p.onFallback != nil {
		p.onFallback(primaryErr)
		return
	}
	log.Printf(
		"[cangting] primary provider %s failed before first response (%v); falling back to %s/%s",
		p.primary.Name(), primaryErr, p.fallbackSpec.Provider, p.fallbackSpec.Model,
	)
}

func (p *mdlFallbackProvider) combineError(primaryErr, fallbackErr error) error {
	return fmt.Errorf(
		"agent: primary provider %s failed (%w); fallback %s/%s also failed (%w)",
		p.primary.Name(), primaryErr, p.fallbackSpec.Provider, p.fallbackSpec.Model, fallbackErr,
	)
}

func mdlBuildFallbackRequest(req *model.GenerateRequest, spec model.ModelSpec) *model.GenerateRequest {
	cloned := mdlCloneGenerateRequest(req)
	if cloned == nil {
		cloned = &model.GenerateRequest{}
	}
	cloned.Model = spec.Clone()
	if spec.MaxOutput > 0 && cloned.MaxTokens > spec.MaxOutput {
		cloned.MaxTokens = spec.MaxOutput
	}
	return cloned
}

func mdlCloneGenerateRequest(req *model.GenerateRequest) *model.GenerateRequest {
	if req == nil {
		return nil
	}
	return req.Clone()
}

func mdlFlushEvents(ctx context.Context, outCh chan<- model.StreamEvent, events []model.StreamEvent) bool {
	for _, ev := range events {
		if !mdlSendEvent(ctx, outCh, ev) {
			return false
		}
	}
	return true
}

func mdlSendEvent(ctx context.Context, outCh chan<- model.StreamEvent, ev model.StreamEvent) bool {
	select {
	case outCh <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}
