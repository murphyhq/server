package router

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"strings"
	"time"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/tracer"
	"github.com/murphyhq/server/services/notifications"
)

func (s *Server) GetEmailProvider(ctx context.Context, _ GetEmailProviderRequestObject) (_ GetEmailProviderResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	provider, err := s.notifications.EmailProvider(ctx)
	if err != nil {
		return nil, err
	}
	return GetEmailProvider200JSONResponse(toEmailProvider(provider)), nil
}

func (s *Server) SetEmailProvider(ctx context.Context, request SetEmailProviderRequestObject) (_ SetEmailProviderResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	in := request.Body
	provider, err := s.notifications.SetEmailProvider(ctx, &murphy.EmailProvider{
		Type: murphy.EmailProviderTypeFromText(string(in.Type)), From: in.From, Host: in.Host, Port: in.Port,
		Username: text(in.Username), Secret: text(in.Secret),
	})
	if err != nil {
		return nil, err
	}
	return SetEmailProvider200JSONResponse(toEmailProvider(provider)), nil
}

func (s *Server) RemoveEmailProvider(ctx context.Context, _ RemoveEmailProviderRequestObject) (_ RemoveEmailProviderResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if err := s.notifications.RemoveEmailProvider(ctx); err != nil {
		return nil, err
	}
	return RemoveEmailProvider204Response{}, nil
}

func toEmailProvider(provider *murphy.EmailProvider) EmailProvider {
	out := EmailProvider{
		Type: EmailProviderType(provider.GetType().Text()), From: provider.GetFrom(), Host: provider.GetHost(), Port: provider.GetPort(),
		Username: provider.GetUsername(), Secret: provider.GetSecret(), UpdatedAt: provider.GetUpdatedAt().AsTime(),
		Status: EmailProviderStatus(provider.GetStatus().Text()), Problem: provider.GetProblem(),
	}
	if at := provider.GetCheckedAt(); at != nil {
		checked := at.AsTime()
		out.CheckedAt = &checked
	}
	return out
}

func (s *Server) SendTestPage(ctx context.Context, request SendTestPageRequestObject) (_ SendTestPageResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	var contactMethod string
	if request.Body != nil && request.Body.ContactMethod != nil {
		contactMethod = request.Body.ContactMethod.Id
	}
	page, err := s.notifications.SendTestPage(ctx, sessionFrom(ctx).userID(), contactMethod)
	if err != nil {
		return nil, err
	}
	return SendTestPage202JSONResponse(toTestPage(page)), nil
}

func (s *Server) GetTestPage(ctx context.Context, request GetTestPageRequestObject) (_ GetTestPageResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	page, err := s.notifications.TestPage(ctx, sessionFrom(ctx).userID(), request.Id)
	if err != nil {
		return nil, err
	}
	return GetTestPage200JSONResponse(toTestPage(page)), nil
}

func toTestPage(page *notifications.TestPage) TestPage {
	out := TestPage{Id: page.ID, CreatedAt: page.CreatedAt, Deliveries: make([]TestDelivery, len(page.Deliveries))}
	for i, delivery := range page.Deliveries {
		out.Deliveries[i] = TestDelivery{ContactMethod: ref(delivery.ContactMethodID), Channel: ContactMethodType(delivery.Channel.Text()), Status: TestDeliveryStatus(delivery.Status)}
		if delivery.Failure != "" {
			failure := delivery.Failure
			out.Deliveries[i].Failure = &failure
		}
	}
	return out
}

var emailActionPage = template.Must(template.New("email-action").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer">
<title>Murphy</title>
<style>body{font-family:system-ui,sans-serif;max-width:32rem;margin:4rem auto;padding:0 1rem;line-height:1.5}button{font:inherit;padding:.6rem 1.2rem}</style>
</head>
<body>
<h1>{{.Heading}}</h1>
<p>{{.Message}}</p>
{{if .Button}}<form method="post"><button type="submit">{{.Button}}</button></form>{{end}}
</body>
</html>
`))

type emailActionView struct {
	Heading, Message, Button string
}

func (s *Server) ShowEmailAction(ctx context.Context, request ShowEmailActionRequestObject) (_ ShowEmailActionResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	page, err := s.emailAction(ctx, request.Token, false)
	if err != nil {
		return nil, err
	}
	return ShowEmailAction200TexthtmlResponse{Body: page, ContentLength: int64(page.Len())}, nil
}

func (s *Server) TakeEmailAction(ctx context.Context, request TakeEmailActionRequestObject) (_ TakeEmailActionResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	page, err := s.emailAction(ctx, request.Token, true)
	if err != nil {
		return nil, err
	}
	return TakeEmailAction200TexthtmlResponse{Body: page, ContentLength: int64(page.Len())}, nil
}

func (s *Server) emailAction(ctx context.Context, token string, confirmed bool) (*bytes.Buffer, error) {
	action, err := notifications.ReadEmailAction(token, s.publicKeys, time.Now())
	if err != nil {
		return refusedEmailAction(err)
	}
	incident, err := s.incidents.ActOnLink(ctx, action, confirmed)
	if err != nil {
		return refusedEmailAction(err)
	}
	verb := "Acknowledge"
	if action.GetKind() == murphy.EmailActionKind_EMAIL_ACTION_KIND_RESOLVE {
		verb = "Resolve"
	}
	headline := fmt.Sprintf("#%d %s", incident.GetNumber(), incident.GetTitle())
	view := emailActionView{Heading: verb + "d " + headline, Message: "It's on the incident's timeline under your name."}
	if !confirmed {
		n := newNames()
		who := n.user(action.GetUserId())
		if err := s.name(ctx, n); err != nil {
			return nil, err
		}
		view = emailActionView{Heading: verb + " " + headline + "?", Message: "You're doing this as " + *who.Name + ".", Button: verb}
	}
	return renderEmailAction(view)
}

func refusedEmailAction(err error) (*bytes.Buffer, error) {
	var refusal *murphy.FieldError
	if !errors.As(err, &refusal) {
		return nil, err
	}
	reason := refusal.Reason
	return renderEmailAction(emailActionView{Heading: "This link can't be used", Message: strings.ToUpper(reason[:1]) + reason[1:] + "."})
}

func renderEmailAction(view emailActionView) (*bytes.Buffer, error) {
	var page bytes.Buffer
	if err := emailActionPage.Execute(&page, view); err != nil {
		return nil, err
	}
	return &page, nil
}
