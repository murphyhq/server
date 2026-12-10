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

func (s *Server) ListConnections(ctx context.Context, request ListConnectionsRequestObject) (_ ListConnectionsResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	found, next, err := s.connections.ListConnections(ctx, page(request.Params.Limit, request.Params.Cursor))
	if err != nil {
		return nil, err
	}
	items := make([]Connection, len(found))
	for i, connection := range found {
		items[i] = toConnection(connection)
	}
	return ListConnections200JSONResponse{Items: items, NextCursor: next}, nil
}

func (s *Server) CreateConnection(ctx context.Context, request CreateConnectionRequestObject) (_ CreateConnectionResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	connection, err := s.connections.CreateConnection(ctx, fromConnectionInput("", request.Body))
	if err != nil {
		return nil, err
	}
	return CreateConnection201JSONResponse(toConnection(connection)), nil
}

func (s *Server) GetConnection(ctx context.Context, request GetConnectionRequestObject) (_ GetConnectionResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	connection, err := s.connections.GetConnection(ctx, request.Id)
	if err != nil {
		return nil, err
	}
	return GetConnection200JSONResponse(toConnection(connection)), nil
}

func (s *Server) UpdateConnection(ctx context.Context, request UpdateConnectionRequestObject) (_ UpdateConnectionResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	connection, err := s.connections.UpdateConnection(ctx, fromConnectionInput(request.Id, request.Body))
	if err != nil {
		return nil, err
	}
	return UpdateConnection200JSONResponse(toConnection(connection)), nil
}

func (s *Server) DeleteConnection(ctx context.Context, request DeleteConnectionRequestObject) (_ DeleteConnectionResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if err := s.connections.DeleteConnection(ctx, request.Id); err != nil {
		return nil, err
	}
	return DeleteConnection204Response{}, nil
}

func fromConnectionInput(id string, in *ConnectionInput) *murphy.Connection {
	return &murphy.Connection{
		Id: id, Name: in.Name, Type: murphy.ConnectionTypeFromText(string(in.Type)), Secret: text(in.Secret),
		Settings: &murphy.Connection_Email{Email: &murphy.EmailSettings{
			From: in.Email.From, Host: in.Email.Host, Port: in.Email.Port, Username: text(in.Email.Username),
		}},
	}
}

func toConnection(connection *murphy.Connection) Connection {
	out := Connection{
		Id: connection.GetId(), Name: connection.GetName(), Type: ConnectionType(connection.GetType().Text()),
		Secret: connection.GetSecret(), Status: ConnectionStatus(connection.GetStatus().Text()), Problem: connection.GetProblem(),
		CreatedAt: connection.GetCreatedAt().AsTime(), UpdatedAt: connection.GetUpdatedAt().AsTime(),
	}
	if email := connection.GetEmail(); email != nil {
		out.Email = &EmailSettings{From: email.GetFrom(), Host: email.GetHost(), Port: email.GetPort(), Username: new(email.GetUsername())}
	}
	if at := connection.GetCheckedAt(); at != nil {
		out.CheckedAt = new(at.AsTime())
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
