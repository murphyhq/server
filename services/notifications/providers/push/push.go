package push

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/relay"
	"github.com/murphyhq/server/internal/tracer"
	"github.com/murphyhq/server/services/notifications"
)

type Pushes struct {
	client *relay.ClientWithResponses
	server string
}

var _ notifications.Provider = (*Pushes)(nil)

func New(client *relay.ClientWithResponses, server string) *Pushes {
	return &Pushes{client: client, server: server}
}

func (p *Pushes) Send(ctx context.Context, notification *murphy.Notification) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	body := relay.SendPushJSONRequestBody{
		Id:       notification.GetId(),
		Platform: relay.Platform(notification.GetContactMethod().GetPushPlatform().Text()),
		Token:    notification.GetContactMethod().GetAddress(),
		Category: categoryOf(notification.GetReason()),
		Server:   p.server,
	}
	kind, id := notifications.SubjectOf(notification)
	body.Subject = relay.Subject{Type: kind, Id: id}
	if traceparent := tracer.Inject(ctx)["traceparent"]; traceparent != "" {
		body.Traceparent = &traceparent
	}
	response, err := p.client.SendPush(ctx, body)
	if err != nil {
		return fmt.Errorf("couldn't reach the push relay: %w", err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusGone, http.StatusNotFound:
		return &notifications.RefusedError{Reason: "the phone is no longer registered for pushes, so it's disabled until the app registers again", Gone: true}
	case http.StatusUnauthorized:
		return &notifications.RefusedError{Reason: "the push relay doesn't accept this install's key"}
	case http.StatusBadRequest:
		return &notifications.RefusedError{Reason: "the push relay refused the push"}
	default:
		return fmt.Errorf("the push relay answered %s", response.Status)
	}
}

func categoryOf(reason murphy.NotificationReason) relay.Category {
	switch reason {
	case murphy.NotificationReason_NOTIFICATION_REASON_ACKNOWLEDGED, murphy.NotificationReason_NOTIFICATION_REASON_RESOLVED,
		murphy.NotificationReason_NOTIFICATION_REASON_SHIFT_STARTING, murphy.NotificationReason_NOTIFICATION_REASON_SHIFT_ENDED,
		murphy.NotificationReason_NOTIFICATION_REASON_OVERRIDE_CREATED, murphy.NotificationReason_NOTIFICATION_REASON_OVERRIDE_DELETED:
		return relay.Update
	case murphy.NotificationReason_NOTIFICATION_REASON_TEST:
		return relay.Test
	default:
		return relay.Page
	}
}
