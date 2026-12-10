package email

import (
	"bytes"
	"context"
	"crypto/x509"
	"fmt"
	"html/template"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/smtp"
	"github.com/murphyhq/server/internal/tracer"
	"github.com/murphyhq/server/services/notifications"
)

type Emails struct {
	roots  *x509.CertPool
	links  *notifications.EmailLinks
	active atomic.Pointer[transport]
}

type transport struct {
	server smtp.Server
	from   *mail.Address
}

var _ notifications.Provider = (*Emails)(nil)

func New(roots *x509.CertPool, links *notifications.EmailLinks) *Emails {
	return &Emails{roots: roots, links: links}
}

func (e *Emails) Use(ctx context.Context, provider *murphy.EmailProvider, secret string) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	from, err := mail.ParseAddress(provider.GetFrom())
	if err != nil {
		return fmt.Errorf("the sender %q isn't an email address", provider.GetFrom())
	}
	next := &transport{from: from, server: smtp.Server{
		Host: provider.GetHost(), Port: int(provider.GetPort()), Username: provider.GetUsername(), Password: secret, Roots: e.roots,
	}}
	if err := next.server.Check(ctx); err != nil {
		e.active.CompareAndSwap(nil, next)
		return err
	}
	e.active.Store(next)
	return nil
}

func (e *Emails) Stop() {
	e.active.Store(nil)
}

func (e *Emails) Send(ctx context.Context, notification *murphy.Notification) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	current := e.active.Load()
	if current == nil {
		return &notifications.RefusedError{Reason: "Murphy has no email provider"}
	}
	to, err := mail.ParseAddress(notification.GetContactMethod().GetAddress())
	if err != nil {
		return &notifications.RefusedError{Reason: "the contact method isn't an email address"}
	}
	err = current.server.Send(ctx, current.from.Address, to.Address, Message(current.from, to, notification, e.links, time.Now()))
	if smtp.Permanent(err) {
		return &notifications.RefusedError{Reason: err.Error()}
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

func Message(from, to *mail.Address, notification *murphy.Notification, links *notifications.EmailLinks, at time.Time) []byte {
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
	subject := "[Murphy] " + words.Title
	_, domain, _ := strings.Cut(from.Address, "@")

	var out bytes.Buffer
	parts := multipart.NewWriter(&out)
	header := func(name, value string) { fmt.Fprintf(&out, "%s: %s\r\n", name, value) }
	header("From", from.String())
	header("To", to.String())
	header("Subject", mime.QEncoding.Encode("utf-8", subject))
	header("Date", at.Format(time.RFC1123Z))
	header("Message-ID", fmt.Sprintf("<%s@%s>", notification.GetId(), domain))
	header("Auto-Submitted", "auto-generated")
	header("MIME-Version", "1.0")
	header("Content-Type", "multipart/alternative; boundary="+parts.Boundary())
	out.WriteString("\r\n")
	writePart(parts, "text/plain", strings.Join(text, "\r\n")+"\r\n")
	writePart(parts, "text/html", page.String())
	_ = parts.Close()
	return out.Bytes()
}

func writePart(parts *multipart.Writer, kind, content string) {
	part, _ := parts.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {kind + "; charset=utf-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	body := quotedprintable.NewWriter(part)
	_, _ = body.Write([]byte(content))
	_ = body.Close()
}
