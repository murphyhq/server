package email

import (
	"bytes"
	"context"
	"crypto/x509"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"sync/atomic"
	"time"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/smtp"
	"github.com/murphyhq/server/internal/tracer"
	"github.com/murphyhq/server/services/connections"
)

type Message struct {
	ID      string
	To      string
	Subject string
	Text    string
	HTML    string
}

type Email struct {
	roots  *x509.CertPool
	active atomic.Pointer[transport]
}

type transport struct {
	server smtp.Server
	from   *mail.Address
}

var _ connections.Connector = (*Email)(nil)

func New(roots *x509.CertPool) *Email {
	return &Email{roots: roots}
}

func (e *Email) Use(ctx context.Context, connection *murphy.Connection, secret string) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	settings := connection.GetEmail()
	from, err := mail.ParseAddress(settings.GetFrom())
	if err != nil {
		return fmt.Errorf("the sender %q isn't an email address", settings.GetFrom())
	}
	next := &transport{from: from, server: smtp.Server{
		Host: settings.GetHost(), Port: int(settings.GetPort()), Username: settings.GetUsername(), Password: secret, Roots: e.roots,
	}}
	if err := next.server.Check(ctx); err != nil {
		e.active.CompareAndSwap(nil, next)
		return err
	}
	e.active.Store(next)
	return nil
}

func (e *Email) Stop() {
	e.active.Store(nil)
}

func (e *Email) Send(ctx context.Context, message Message) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	current := e.active.Load()
	if current == nil {
		return &connections.RefusedError{Reason: "Murphy has no email connection"}
	}
	to, err := mail.ParseAddress(message.To)
	if err != nil {
		return &connections.RefusedError{Reason: "the address isn't an email address"}
	}
	err = current.server.Send(ctx, current.from.Address, to.Address, Compose(current.from, to, message, time.Now()))
	if smtp.Permanent(err) {
		return &connections.RefusedError{Reason: err.Error()}
	}
	return err
}

func Compose(from, to *mail.Address, message Message, at time.Time) []byte {
	_, domain, _ := strings.Cut(from.Address, "@")
	var out bytes.Buffer
	parts := multipart.NewWriter(&out)
	header := func(name, value string) { fmt.Fprintf(&out, "%s: %s\r\n", name, value) }
	header("From", from.String())
	header("To", to.String())
	header("Subject", mime.QEncoding.Encode("utf-8", message.Subject))
	header("Date", at.Format(time.RFC1123Z))
	header("Message-ID", fmt.Sprintf("<%s@%s>", message.ID, domain))
	header("Auto-Submitted", "auto-generated")
	header("MIME-Version", "1.0")
	header("Content-Type", "multipart/alternative; boundary="+parts.Boundary())
	out.WriteString("\r\n")
	writePart(parts, "text/plain", message.Text)
	writePart(parts, "text/html", message.HTML)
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
