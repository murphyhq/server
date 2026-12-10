package email_test

import (
	"bytes"
	"crypto/ed25519"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
	connector "github.com/murphyhq/server/services/connections/connectors/email"
	"github.com/murphyhq/server/services/notifications"
	"github.com/murphyhq/server/services/notifications/providers/email"
)

func page(title string, reason murphy.NotificationReason) *murphy.Notification {
	return &murphy.Notification{
		Id: "0195f3a0-0000-7000-8000-000000000001", Reason: reason,
		Incident: &murphy.Incident{
			Number: 14, Title: title, Status: murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED, Urgency: murphy.Urgency_URGENCY_HIGH,
		},
		ContactMethod: &murphy.ContactMethod{Type: murphy.ContactMethodType_CONTACT_METHOD_TYPE_EMAIL, Address: "ana@example.com"},
	}
}

func read(t *testing.T, notification *murphy.Notification) (*mail.Message, string) {
	t.Helper()
	return readWith(t, notification, nil)
}

func readWith(t *testing.T, notification *murphy.Notification, links *notifications.EmailLinks) (*mail.Message, string) {
	t.Helper()
	from := &mail.Address{Name: "Murphy", Address: "murphy@example.com"}
	at := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	raw := connector.Compose(from, &mail.Address{Address: "ana@example.com"}, email.Compose(notification, links, at), at)
	message, err := mail.ReadMessage(bytes.NewReader(raw))
	require.NoError(t, err)
	subject, err := new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject"))
	require.NoError(t, err)
	return message, subject
}

func parts(t *testing.T, message *mail.Message) map[string]string {
	t.Helper()
	_, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	require.NoError(t, err)
	found := map[string]string{}
	reader := multipart.NewReader(message.Body, params["boundary"])
	for part, err := reader.NextPart(); err == nil; part, err = reader.NextPart() {
		content, readErr := io.ReadAll(part)
		require.NoError(t, readErr)
		kind, _, _ := strings.Cut(part.Header.Get("Content-Type"), ";")
		found[kind] = string(content)
	}
	return found
}

func TestAPageIsAnEmailInTextAndHTMLNamingTheIncident(t *testing.T) {
	message, subject := read(t, page("Resolver timeouts from eu-west-1 pods", murphy.NotificationReason_NOTIFICATION_REASON_PAGED))

	body := parts(t, message)
	assert.Equal(t, "[Murphy] #14 Resolver timeouts from eu-west-1 pods", subject)
	assert.Equal(t, `"Murphy" <murphy@example.com>`, message.Header.Get("From"))
	assert.Equal(t, "<ana@example.com>", message.Header.Get("To"))
	assert.Equal(t, "auto-generated", message.Header.Get("Auto-Submitted"), "out-of-office replies stay away")
	assert.Equal(t, "<0195f3a0-0000-7000-8000-000000000001@example.com>", message.Header.Get("Message-ID"))
	assert.Contains(t, body["text/plain"], "Urgency: high")
	assert.Contains(t, body["text/html"], "Urgency: high")
}

func TestAPageEmailHasButtonsToAcknowledgeAndResolveButAFollowUpDoesNot(t *testing.T) {
	_, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	links := notifications.NewEmailLinks(key, "https://murphy.example.com")
	paged, _ := readWith(t, page("Disk full", murphy.NotificationReason_NOTIFICATION_REASON_PAGED), links)
	told, _ := readWith(t, page("Disk full", murphy.NotificationReason_NOTIFICATION_REASON_ACKNOWLEDGED), links)

	pagedBody, toldBody := parts(t, paged), parts(t, told)
	assert.Contains(t, pagedBody["text/plain"], "Acknowledge: https://murphy.example.com/v1/email-actions/")
	assert.Contains(t, pagedBody["text/plain"], "Resolve: https://murphy.example.com/v1/email-actions/")
	assert.Regexp(t, `<a href="https://murphy\.example\.com/v1/email-actions/[^"]+"[^>]*>Acknowledge</a>`, pagedBody["text/html"])
	assert.Regexp(t, `<a href="https://murphy\.example\.com/v1/email-actions/[^"]+"[^>]*>Resolve</a>`, pagedBody["text/html"])
	assert.NotContains(t, toldBody["text/plain"], "/v1/email-actions/")
	assert.NotContains(t, toldBody["text/html"], "/v1/email-actions/")
}

func TestFollowUpsSayWhatHappened(t *testing.T) {
	_, acknowledged := read(t, page("Disk full", murphy.NotificationReason_NOTIFICATION_REASON_ACKNOWLEDGED))
	_, resolved := read(t, page("Disk full", murphy.NotificationReason_NOTIFICATION_REASON_RESOLVED))

	assert.Equal(t, "[Murphy] Acknowledged: #14 Disk full", acknowledged)
	assert.Equal(t, "[Murphy] Resolved: #14 Disk full", resolved)
}

func TestSomeonePagedByHandSaysWhoAskedAndWhy(t *testing.T) {
	asked := page("Disk full", murphy.NotificationReason_NOTIFICATION_REASON_PAGED)
	asked.Manual = &murphy.ManualPage{ActorName: "Cy", Message: "Can you look at the database?"}

	message, subject := read(t, asked)

	body, err := io.ReadAll(quotedprintable.NewReader(message.Body))
	require.NoError(t, err)
	assert.Equal(t, "[Murphy] Cy paged you: #14 Disk full", subject)
	assert.Contains(t, string(body), "Cy paged you by hand.")
	assert.Contains(t, string(body), "Can you look at the database?")
}

func TestATitleCantAddHeaders(t *testing.T) {
	message, subject := read(t, page("Disk full\r\nBcc: someone@example.org", murphy.NotificationReason_NOTIFICATION_REASON_PAGED))

	assert.Empty(t, message.Header.Get("Bcc"))
	assert.Equal(t, "[Murphy] #14 Disk full Bcc: someone@example.org", subject)
}

func TestWithoutAnEmailConnectionAnEmailFailsAtOnce(t *testing.T) {
	err := email.New(connector.New(nil), nil).Send(t.Context(), page("Disk full", murphy.NotificationReason_NOTIFICATION_REASON_PAGED))

	var refused *notifications.RefusedError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, "Murphy has no email connection", refused.Reason)
}

func TestATestPageSaysWhatItIs(t *testing.T) {
	test := page("", murphy.NotificationReason_NOTIFICATION_REASON_TEST)
	test.Incident, test.TestId = nil, "test-1"

	message, subject := read(t, test)

	body, err := io.ReadAll(message.Body)
	require.NoError(t, err)
	assert.Equal(t, "[Murphy] Test page", subject)
	assert.Contains(t, string(body), "Murphy can reach you here")
}

func TestAShiftReminderSaysWhenInThePersonsOwnTime(t *testing.T) {
	reminder := page("", murphy.NotificationReason_NOTIFICATION_REASON_SHIFT_STARTING)
	reminder.Incident = nil
	reminder.ShiftReminder = &murphy.ShiftReminder{
		Shift: &murphy.Shift{ScheduleId: "schedule-1", ScheduleName: "platform", StartsAt: timestamppb.New(time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC))},
	}
	reminder.TimeZone = "America/Sao_Paulo"

	message, subject := read(t, reminder)

	body, err := io.ReadAll(quotedprintable.NewReader(message.Body))
	require.NoError(t, err)
	assert.Equal(t, "[Murphy] Your on-call shift on platform starts at 06:00", subject)
	assert.Contains(t, string(body), "starts Monday 30 November at 06:00, Sao Paulo time.")
}

func TestSomeoneCoveredHearsWhoTakesTheirShiftAndWhen(t *testing.T) {
	notice := page("", murphy.NotificationReason_NOTIFICATION_REASON_OVERRIDE_CREATED)
	notice.Incident, notice.UserId, notice.TimeZone = nil, "bo", "Europe/Lisbon"
	from := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	notice.Cover = &murphy.CoverNotice{
		Override:     &murphy.Override{Id: "override-1", UserId: "ana"},
		ScheduleName: "platform", CoveringName: "Ana Costa",
		Shift: &murphy.Shift{UserId: "bo", StartsAt: timestamppb.New(from), EndsAt: timestamppb.New(from.Add(8 * time.Hour))},
	}

	message, subject := read(t, notice)

	body, err := io.ReadAll(quotedprintable.NewReader(message.Body))
	require.NoError(t, err)
	assert.Equal(t, "[Murphy] Ana Costa is covering your shift on platform", subject)
	assert.Contains(t, string(body), "Ana Costa is on call for platform instead of you from Tuesday 1 December at 09:00 to 17:00, Lisbon time.")
}
