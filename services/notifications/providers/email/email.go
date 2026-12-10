package email

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"slices"
	"strings"
	"time"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/tracer"
	"github.com/murphyhq/server/services/connections"
	connector "github.com/murphyhq/server/services/connections/connectors/email"
	"github.com/murphyhq/server/services/notifications"
)

type Sender interface {
	Send(ctx context.Context, message connector.Message) error
}

type Emails struct {
	sender Sender
	links  *notifications.EmailLinks
}

var _ notifications.Provider = (*Emails)(nil)

func New(sender Sender, links *notifications.EmailLinks) *Emails {
	return &Emails{sender: sender, links: links}
}

func (e *Emails) Send(ctx context.Context, notification *murphy.Notification) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	err = e.sender.Send(ctx, Compose(notification, e.links, time.Now()))
	var refused *connections.RefusedError
	if errors.As(err, &refused) {
		return &notifications.RefusedError{Reason: refused.Reason}
	}
	return err
}

var emailPage = template.Must(template.New("email").Parse(`<!doctype html>
<html lang="en">
<body style="margin:0;padding:24px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;font-size:16px;line-height:1.5;color:#111827">
{{range .Lines}}{{if .}}<p style="margin:0 0 4px">{{.}}</p>{{else}}<div style="height:12px"></div>{{end}}
{{end}}{{if .Acknowledge}}<p style="margin:24px 0 0">
<a href="{{.Acknowledge}}" style="display:inline-block;padding:10px 20px;margin:0 8px 8px 0;border-radius:6px;background:#111827;color:#ffffff;text-decoration:none;font-weight:600">Acknowledge</a>
<a href="{{.Resolve}}" style="display:inline-block;padding:9px 19px;margin:0 8px 8px 0;border-radius:6px;border:1px solid #111827;color:#111827;text-decoration:none;font-weight:600">Resolve</a>
</p>
{{end}}</body>
</html>
`))

type emailView struct {
	Lines                []string
	Acknowledge, Resolve string
}

func Compose(notification *murphy.Notification, links *notifications.EmailLinks, at time.Time) connector.Message {
	words := notifications.WordsFor(notification)
	view := emailView{Lines: words.Lines}
	text := words.Lines
	if links != nil && notification.GetReason() == murphy.NotificationReason_NOTIFICATION_REASON_PAGED && notification.GetIncident() != nil {
		view.Acknowledge = links.For(notification, murphy.EmailActionKind_EMAIL_ACTION_KIND_ACKNOWLEDGE, at)
		view.Resolve = links.For(notification, murphy.EmailActionKind_EMAIL_ACTION_KIND_RESOLVE, at)
		text = append(slices.Clone(text), "", "Acknowledge: "+view.Acknowledge, "Resolve: "+view.Resolve)
	}
	var page bytes.Buffer
	_ = emailPage.Execute(&page, view)
	return connector.Message{
		ID:      notification.GetId(),
		To:      notification.GetContactMethod().GetAddress(),
		Subject: "[Murphy] " + words.Title,
		Text:    strings.Join(text, "\r\n") + "\r\n",
		HTML:    page.String(),
	}
}
