package handlers

import (
	"context"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/tracer"
)

func (h *Handlers) OverrideCreated(ctx context.Context, envelope *murphy.Envelope) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return h.notifications.OverrideCreated(ctx, envelope.GetId(), envelope.GetOverride().GetCurrent())
}

func (h *Handlers) OverrideDeleted(ctx context.Context, envelope *murphy.Envelope) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return h.notifications.OverrideDeleted(ctx, envelope.GetId(), envelope.GetOverride().GetPrevious())
}
