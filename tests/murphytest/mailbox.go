package murphytest

import (
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/murphyhq/server/client"
)

const MailPort = 1025

type Mail struct {
	ID      string
	Subject string
	From    struct{ Address string }
	To      []struct{ Address string }
}

type Mailbox struct {
	t       T
	address string
}

func NewMailbox(t T, address string) *Mailbox {
	return &Mailbox{t: t, address: address}
}

func (b *Mailbox) WaitForMail(count int) []Mail {
	b.t.Helper()
	var found []Mail
	require.EventuallyWithT(b.t, func(c *assert.CollectT) {
		found = b.mail(c)
		assert.Len(c, found, count, "mail to %s", b.address)
	}, Settle, tick)
	return found
}

func (b *Mailbox) Link(mail Mail, label string) string {
	b.t.Helper()
	response, err := http.Get(mailpitURL + "/api/v1/message/" + mail.ID)
	require.NoError(b.t, err)
	defer func() { _ = response.Body.Close() }()
	var message struct{ Text string }
	require.NoError(b.t, json.NewDecoder(response.Body).Decode(&message))
	for _, line := range strings.Split(message.Text, "\n") {
		if link, found := strings.CutPrefix(strings.TrimSpace(line), label+": "); found {
			return link
		}
	}
	require.Failf(b.t, "no link in the mail", "%q in %q", label, message.Text)
	return ""
}

func (b *Mailbox) GetsNoMoreFor(count int, wait time.Duration) {
	b.t.Helper()
	require.Never(b.t, func() bool {
		c := &assert.CollectT{}
		return len(b.mail(c)) > count
	}, wait, time.Second, "more than %d mails to %s", count, b.address)
}

func (b *Mailbox) mail(c *assert.CollectT) []Mail {
	response, err := http.Get(mailpitURL + "/api/v1/search?query=" + url.QueryEscape(`to:"`+b.address+`"`))
	if !assert.NoError(c, err) {
		return nil
	}
	defer func() { _ = response.Body.Close() }()
	var page struct{ Messages []Mail }
	if !assert.NoError(c, json.NewDecoder(response.Body).Decode(&page)) {
		return nil
	}
	return page.Messages
}

func MailCA(t T) *x509.CertPool {
	t.Helper()
	_, here, _, _ := runtime.Caller(0)
	pem, err := os.ReadFile(filepath.Join(filepath.Dir(here), "..", "..", ".murphy", "mail", "ca.crt"))
	require.NoError(t, err, "the local mail CA, made by compose's mail-certs")
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(pem))
	return roots
}

func Mailpit(secret string) client.ConnectionInput {
	return client.ConnectionInput{
		Name: "Mailpit", Type: client.ConnectionTypeEmail, Secret: &secret,
		Email: client.EmailSettings{From: "Murphy <murphy@murphy.test>", Host: MailServerFromMurphy, Port: MailPort, Username: new("murphy")},
	}
}

func (m *Murphy) EmailThroughMailpit() {
	m.t.Helper()
	m.SetEmailConnection(Mailpit("env://MURPHY_SECRET_SMTP_PASSWORD"))
	m.WaitForEmailConnection(client.ConnectionStatusReady)
}

func (m *Murphy) SetEmailConnection(input client.ConnectionInput) {
	m.t.Helper()
	if m.emailConnection() == nil {
		created, err := m.API.CreateConnectionWithResponse(m.t.Context(), nil, input)
		require.NoError(m.t, err)
		if created.StatusCode() == http.StatusCreated {
			return
		}
	}
	updated, err := m.API.UpdateConnectionWithResponse(m.t.Context(), m.emailConnection().Id, input)
	m.ok(updated, err, "update the email connection")
}

func (m *Murphy) WaitForEmailConnection(status client.ConnectionStatus) client.Connection {
	m.t.Helper()
	var last client.Connection
	require.EventuallyWithT(m.t, func(c *assert.CollectT) {
		found := m.emailConnection()
		if assert.NotNil(c, found, "an email connection") {
			last = *found
			assert.Equal(c, status, last.Status, last.Problem)
		}
	}, Settle, tick)
	return last
}

func (m *Murphy) emailConnection() *client.Connection {
	m.t.Helper()
	listed, err := m.API.ListConnectionsWithResponse(m.t.Context(), &client.ListConnectionsParams{Limit: new(100)})
	m.ok(listed, err, "list connections")
	for _, connection := range listed.JSON200.Items {
		if connection.Type == client.ConnectionTypeEmail {
			return &connection
		}
	}
	return nil
}
