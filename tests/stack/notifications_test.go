//go:build stack

package stack

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/murphyhq/server/client"
	"github.com/murphyhq/server/services/notifications/providers/webhook"
	"github.com/murphyhq/server/tests/murphytest"
)

func TestAPageReachesEveryContactMethodOfEveryonePaged(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User(murphytest.WithWebhook(), murphytest.WithPhone(), murphytest.ReachedAtOnce())
	service := m.Service(murphytest.Pages(ana.Target()))

	incident := service.Fire("disk-full")

	incident.WaitFor(
		murphytest.Paged(ana),
		murphytest.Notified(ana, client.ContactMethodTypeWebhook),
		murphytest.Notified(ana, client.ContactMethodTypePush),
	)
	page := ana.Webhook().WaitForWebhooks(1)[0]
	assert.True(t, page.Verified, "signed with a key the API publishes")
	assert.Equal(t, webhook.IncidentPaged, page.Body.Type)
	assert.Equal(t, incident.ID, page.Body.Data.Incident.Id)
	assert.Equal(t, ana.ID, page.Body.Data.User.Id)
	assert.Equal(t, ana.Webhook().ContactMethodID, page.Body.Data.ContactMethod.Id)
	require.NotNil(t, page.Body.Data.Escalation)
	assert.Equal(t, int32(1), page.Body.Data.Escalation.Level)
}

func TestAPageReachesAPhoneThroughTheRelay(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User(murphytest.WithPhone())
	service := m.Service(murphytest.Pages(ana.Target()))

	incident := service.Fire("disk-full")

	incident.WaitFor(murphytest.Paged(ana), murphytest.Notified(ana, client.ContactMethodTypePush))
	push := ana.Phone().WaitForPushes(1)[0]
	assert.Equal(t, "ios", push.Platform)
	assert.Equal(t, "page", push.Category)
	assert.Equal(t, "incident", push.Subject.Type)
	assert.Equal(t, incident.ID, push.Subject.ID)
	assert.Equal(t, m.APIURL(), push.Server)
}

func TestAPhoneWhoseTokenIsGoneIsDisabledAndNotTriedAgain(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User(murphytest.WithGonePhone(), murphytest.WithoutEmail())
	service := m.Service(murphytest.Pages(ana.Target()))
	reason := "the phone is no longer registered for pushes, so it's disabled until the app registers again"

	service.Fire("disk-full").WaitFor(murphytest.NotificationFailedBecause(ana, client.ContactMethodTypePush, reason))
	phone := ana.WaitForDisabledPhone()
	next := service.Fire("cpu-high")

	assert.Equal(t, &reason, phone.DisabledReason)
	next.WaitFor(murphytest.Unreachable(ana))
}

func TestANewTokenEnablesADisabledPhone(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User(murphytest.WithGonePhone())
	m.Service(murphytest.Pages(ana.Target())).Fire("disk-full")
	phone := ana.WaitForDisabledPhone()
	ios := client.Ios

	updated, err := ana.Own().UpdateContactMethodWithResponse(t.Context(), phone.Id, client.ContactMethodInput{Type: client.ContactMethodTypePush, Address: m.Name("device"), Platform: &ios})

	require.NoError(t, err)
	require.Equal(t, http.StatusOK, updated.StatusCode())
	assert.Nil(t, updated.JSON200.DisabledAt)
	assert.Nil(t, updated.JSON200.DisabledReason)
}

func TestTheSameDeadTokenKeepsAPhoneDisabled(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User(murphytest.WithGonePhone())
	m.Service(murphytest.Pages(ana.Target())).Fire("disk-full")
	phone := ana.WaitForDisabledPhone()
	ios := client.Ios

	updated, err := ana.Own().UpdateContactMethodWithResponse(t.Context(), phone.Id, client.ContactMethodInput{Type: client.ContactMethodTypePush, Address: phone.Address, Platform: &ios})

	require.NoError(t, err)
	require.Equal(t, http.StatusOK, updated.StatusCode())
	assert.Equal(t, phone.DisabledAt, updated.JSON200.DisabledAt)
}

func TestSomeoneOnCallIsPagedThroughTheirSchedule(t *testing.T) {
	m := murphytest.New(t)
	team := m.Team()
	ana := m.User(murphytest.WithWebhook())
	primary := m.Schedule(team, ana)
	service := m.Service(murphytest.OwnedBy(team), murphytest.Pages(primary.Target()))

	incident := service.Fire("disk-full")

	incident.WaitFor(murphytest.PagedVia(ana, primary.Target()), murphytest.Notified(ana, client.ContactMethodTypeWebhook))
}

func TestAcknowledgingAndResolvingTellEveryonePaged(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User(murphytest.WithWebhook(), murphytest.Wants(client.IncidentUpdates, client.ContactMethodTypeWebhook))
	service := m.Service(murphytest.Pages(ana.Target()))
	incident := service.Fire("disk-full")
	ana.Webhook().WaitForWebhooks(1)

	incident.Acknowledge()
	incident.Resolve()

	var types []webhook.WebhookType
	for _, received := range ana.Webhook().WaitForWebhooks(3) {
		assert.True(t, received.Verified)
		types = append(types, received.Body.Type)
	}
	assert.ElementsMatch(t, []webhook.WebhookType{webhook.IncidentPaged, webhook.IncidentAcknowledged, webhook.IncidentResolved}, types)
}

func TestAFailingWebhookIsRetriedUntilItIsSent(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User(murphytest.WithWebhook(murphytest.FailsWith(http.StatusServiceUnavailable)))
	service := m.Service(murphytest.Pages(ana.Target()))

	incident := service.Fire("disk-full")

	incident.WaitFor(murphytest.Notified(ana, client.ContactMethodTypeWebhook))
	attempts := ana.Webhook().WaitForWebhooks(2)
	assert.Equal(t, attempts[0].ID, attempts[1].ID, "a retry carries the same webhook-id")
}

func TestARefusedWebhookFailsAtOnce(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User(murphytest.WithWebhook(murphytest.Refuses(http.StatusGone)))
	service := m.Service(murphytest.Pages(ana.Target()))

	incident := service.Fire("disk-full")

	incident.WaitFor(murphytest.NotificationFailedBecause(ana, client.ContactMethodTypeWebhook, "the receiver answered 410"))
	assert.Len(t, ana.Webhook().Received(), 1, "a refused webhook is not sent again")
}

func TestSomeonePagedWithoutContactMethodsIsOnTheTimeline(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User(murphytest.WithoutEmail())
	service := m.Service(murphytest.Pages(ana.Target()))

	incident := service.Fire("disk-full")

	incident.WaitFor(murphytest.Paged(ana), murphytest.NotReachable(ana))
}

func TestALevelThatReachesNobodyMovesOnAtOnce(t *testing.T) {
	m := murphytest.New(t)
	team := m.Team()
	nobody := m.Schedule(team)
	bo := m.User(murphytest.WithWebhook())
	service := m.Service(murphytest.OwnedBy(team), murphytest.Levels(
		murphytest.Level{Delay: time.Hour, Targets: []client.EscalationTarget{nobody.Target()}},
		murphytest.Level{Delay: time.Hour, Targets: []client.EscalationTarget{bo.Target()}},
	))

	incident := service.Fire("disk-full")

	incident.WaitFor(
		murphytest.Entries(client.TimelineEntryTypeEscalationSkipped, client.TimelineEntryTypeEscalated),
		murphytest.Paged(bo),
		murphytest.Notified(bo, client.ContactMethodTypeWebhook),
	)
}

func TestResolvingThroughTheAlertTellsEveryonePaged(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User(murphytest.WithWebhook(), murphytest.Wants(client.IncidentUpdates, client.ContactMethodTypeWebhook))
	service := m.Service(murphytest.Pages(ana.Target()))
	service.Fire("disk-full").WaitFor(murphytest.Notified(ana, client.ContactMethodTypeWebhook))

	service.Recover("disk-full")

	received := ana.Webhook().WaitForWebhooks(2)
	assert.Equal(t, []webhook.WebhookType{webhook.IncidentPaged, webhook.IncidentResolved}, []webhook.WebhookType{received[0].Body.Type, received[1].Body.Type})
}

func TestAPageGivesUpWhenTheNextLevelIsDue(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User(murphytest.WithWebhook(murphytest.Refuses(http.StatusServiceUnavailable)))
	service := m.Service(murphytest.Levels(murphytest.Within(2*time.Second, ana.Target())))

	incident := service.Fire("disk-full")

	incident.WaitFor(murphytest.NotificationFailedBecause(ana, client.ContactMethodTypeWebhook, "still failing after 2s: the receiver answered 503"))
}

func TestWebhooksCarryASignatureFromEveryKeyDuringARotation(t *testing.T) {
	m := murphytest.New(t)
	keys := m.SigningKeys()
	require.Len(t, keys, 2, "the local stack is always mid-rotation")
	ana := m.User(murphytest.WithWebhook())
	service := m.Service(murphytest.Pages(ana.Target()))

	service.Fire("disk-full")

	page := ana.Webhook().WaitForWebhooks(1)[0]
	assert.Equal(t, 2, page.Signatures())
	assert.True(t, page.VerifiesWith(keys[0]), "a receiver still on the old key accepts it")
	assert.True(t, page.VerifiesWith(keys[1]), "a receiver already on the new key accepts it")
}

func TestTheTimelineSaysWhoWasPagedAndHow(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User(murphytest.WithWebhook(), murphytest.WithoutEmail())
	service := m.Service(murphytest.Pages(ana.Target()))

	incident := service.Fire("disk-full")

	incident.WaitFor(
		murphytest.Summaries(client.TimelineEntryTypeEscalated, "Level 1 paged "+ana.Name),
		murphytest.Summaries(client.TimelineEntryTypeNotified, "Paged "+ana.Name+" by webhook"),
	)
}

func TestAContactMethodMurphyCantSendToYetIsRefused(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User()

	created, err := ana.Own().CreateContactMethodWithResponse(t.Context(), nil, client.ContactMethodInput{Type: client.ContactMethodTypeSms, Address: "+14155550100"})

	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, created.StatusCode())
}

func TestSomeoneNewCanBeReachedAtTheirEmail(t *testing.T) {
	m := murphytest.New(t)

	ana := m.User()

	methods := ana.ContactMethods()
	require.Len(t, methods, 1)
	assert.Equal(t, client.ContactMethodTypeEmail, methods[0].Type)
	assert.Equal(t, ana.Email, methods[0].Address)
}

func TestAPageReachesSomeoneByEmail(t *testing.T) {
	m := murphytest.New(t)
	m.EmailThroughMailpit()
	ana := m.User()
	service := m.Service(murphytest.Pages(ana.Target()))

	incident := service.Fire("disk-full")

	mail := ana.Mailbox().WaitForMail(1)
	assert.Contains(t, mail[0].Subject, "disk-full is firing")
	incident.WaitFor(murphytest.Summaries(client.TimelineEntryTypeNotified, "Paged "+ana.Name+" by email"))
}

func TestALinkInAPageEmailAcknowledgesAsWhoeverWasPaged(t *testing.T) {
	m := murphytest.New(t)
	m.EmailThroughMailpit()
	ana := m.User()
	incident := m.Service(murphytest.Pages(ana.Target())).Fire("disk-full")
	mail := ana.Mailbox().WaitForMail(1)
	link := ana.Mailbox().Link(mail[0], "Acknowledge")

	shown := m.Follow(http.MethodGet, link)
	incident.WaitFor(murphytest.Status(client.IncidentStatusTriggered))
	done := m.Follow(http.MethodPost, link)

	assert.Contains(t, shown, "You&#39;re doing this as "+ana.Name)
	assert.Contains(t, done, "Acknowledged #")
	incident.WaitFor(murphytest.Status(client.IncidentStatusAcknowledged), murphytest.Summaries(client.TimelineEntryTypeAcknowledged, "Acknowledged by "+ana.Name))
	assert.Contains(t, m.Follow(http.MethodGet, link+"x"), "This link can&#39;t be used")
}

func TestAPasswordOutsideWhatTheInstallAllowsFailsTheEmailConnection(t *testing.T) {
	m := murphytest.New(t)

	m.SetEmailConnection(murphytest.Mailpit("env://SMTP_PASSWORD"))

	failing := m.WaitForEmailConnection(client.ConnectionStatusFailing)
	assert.Contains(t, failing.Problem, "only variables starting with MURPHY_SECRET_")
}

func TestAnInstallHasOneConnectionOfEachType(t *testing.T) {
	m := murphytest.New(t)
	m.EmailThroughMailpit()

	second, err := m.API.CreateConnectionWithResponse(t.Context(), nil, client.ConnectionInput{
		Name: m.Name("mail"), Type: client.ConnectionTypeEmail, Email: client.EmailSettings{From: "Murphy <murphy@example.com>", Host: "smtp.example.com", Port: 587},
	})
	require.NoError(t, err)

	assert.Equal(t, http.StatusConflict, second.StatusCode())
}

func TestOnlyAdminsSeeOrChangeConnections(t *testing.T) {
	m := murphytest.New(t)
	bo := m.ClientWith(m.SessionAs(murphytest.Bo))

	read, err := bo.ListConnectionsWithResponse(t.Context(), nil)
	require.NoError(t, err)
	created, err := bo.CreateConnectionWithResponse(t.Context(), nil, client.ConnectionInput{
		Name: m.Name("mail"), Type: client.ConnectionTypeEmail, Email: client.EmailSettings{From: "murphy@example.com", Host: "smtp.example.com", Port: 587},
	})
	require.NoError(t, err)

	assert.Equal(t, http.StatusForbidden, read.StatusCode())
	assert.Equal(t, http.StatusForbidden, created.StatusCode())
}

func TestSomeoneChoosesHowTheyArePagedAndCanGoBackToTheDefault(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User(murphytest.WithWebhook())
	email, hook := ana.ContactMethodOf(client.ContactMethodTypeEmail), ana.ContactMethodOf(client.ContactMethodTypeWebhook)
	steps := client.NotificationRuleInput{Steps: []client.NotificationStep{
		{ContactMethod: client.Reference{Id: email.Id}, DelaySeconds: 120},
		{ContactMethod: client.Reference{Id: hook.Id}, DelaySeconds: 0},
	}}

	before, err := ana.Own().ListNotificationRulesWithResponse(t.Context())
	require.NoError(t, err)
	set, err := ana.Own().SetNotificationRuleWithResponse(t.Context(), client.High, steps)
	require.NoError(t, err)
	reset, err := ana.Own().ResetNotificationRuleWithResponse(t.Context(), client.High)
	require.NoError(t, err)
	after, err := ana.Own().ListNotificationRulesWithResponse(t.Context())
	require.NoError(t, err)

	require.Equal(t, http.StatusOK, before.StatusCode())
	assert.Equal(t, []client.NotificationRule{
		{Urgency: client.High, Steps: []client.NotificationStep{{ContactMethod: client.Reference{Id: email.Id}}, {ContactMethod: client.Reference{Id: hook.Id}}}},
		{Urgency: client.Low, Steps: []client.NotificationStep{{ContactMethod: client.Reference{Id: email.Id}}, {ContactMethod: client.Reference{Id: hook.Id}}}},
	}, before.JSON200.Items, "without a phone, the default reaches everything at once")
	require.Equal(t, http.StatusOK, set.StatusCode())
	assert.Equal(t, client.NotificationRule{Urgency: client.High, Custom: true, Steps: []client.NotificationStep{
		{ContactMethod: client.Reference{Id: hook.Id}, DelaySeconds: 0},
		{ContactMethod: client.Reference{Id: email.Id}, DelaySeconds: 120},
	}}, *set.JSON200, "steps come back in the order they fire")
	assert.Equal(t, http.StatusNoContent, reset.StatusCode())
	assert.Equal(t, before.JSON200.Items, after.JSON200.Items)
}

func TestRulesThatWouldDelayEveryNotificationAreRefused(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User()
	email := ana.ContactMethodOf(client.ContactMethodTypeEmail)

	set, err := ana.Own().SetNotificationRuleWithResponse(t.Context(), client.High, client.NotificationRuleInput{Steps: []client.NotificationStep{
		{ContactMethod: client.Reference{Id: email.Id}, DelaySeconds: 300},
	}})

	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, set.StatusCode())
}

func TestNobodyRoutesTheirPagesToSomeoneElsesContactMethod(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User()
	bo := m.Member(murphytest.Bo)

	set, err := bo.API.SetNotificationRuleWithResponse(t.Context(), client.High, client.NotificationRuleInput{Steps: []client.NotificationStep{
		{ContactMethod: client.Reference{Id: ana.ContactMethodOf(client.ContactMethodTypeEmail).Id}, DelaySeconds: 0},
	}})

	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, set.StatusCode())
}

func TestAcknowledgingStopsTheStepsStillWaiting(t *testing.T) {
	m := murphytest.New(t)
	m.EmailThroughMailpit()
	ana := m.User(murphytest.WithWebhook(), murphytest.Wants(client.IncidentUpdates, client.ContactMethodTypeEmail))
	set, err := ana.Own().SetNotificationRuleWithResponse(t.Context(), client.High, client.NotificationRuleInput{Steps: []client.NotificationStep{
		{ContactMethod: client.Reference{Id: ana.Webhook().ContactMethodID}, DelaySeconds: 0},
		{ContactMethod: client.Reference{Id: ana.ContactMethodOf(client.ContactMethodTypeEmail).Id}, DelaySeconds: 10},
	}})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, set.StatusCode())
	incident := m.Service(murphytest.Pages(ana.Target())).Fire("disk-full")
	ana.Webhook().WaitForWebhooks(1)

	incident.Acknowledge()

	told := ana.Mailbox().WaitForMail(1)
	assert.True(t, strings.HasPrefix(told[0].Subject, "[Murphy] Acknowledged:"), "only the acknowledgement reaches her by email: %s", told[0].Subject)
	ana.Mailbox().GetsNoMoreFor(1, 15*time.Second)
}

func TestByDefaultAnUpdateArrivesOnlyByPush(t *testing.T) {
	m := murphytest.New(t)
	m.EmailThroughMailpit()
	ana := m.User(murphytest.WithPhone(), murphytest.WithWebhook(), murphytest.ReachedAtOnce())
	incident := m.Service(murphytest.Pages(ana.Target())).Fire("disk-full")
	ana.Phone().WaitForPushes(1)
	ana.Mailbox().WaitForMail(1)

	incident.Acknowledge()

	pushes := ana.Phone().WaitForPushes(2)
	assert.Equal(t, "update", pushes[1].Category)
	ana.Mailbox().GetsNoMoreFor(1, 5*time.Second)
	assert.Len(t, ana.Webhook().Received(), 1, "only the page")
}

func TestSomeoneChoosesHowUpdatesReachThemAndCanGoBackToTheDefault(t *testing.T) {
	m := murphytest.New(t)
	ana := m.User()

	before, err := ana.Own().ListNotificationPreferencesWithResponse(t.Context())
	require.NoError(t, err)
	off, err := ana.Own().SetNotificationPreferenceWithResponse(t.Context(), client.Covers, client.NotificationPreferenceInput{Channels: []client.ContactMethodType{}})
	require.NoError(t, err)
	reset, err := ana.Own().ResetNotificationPreferenceWithResponse(t.Context(), client.Covers)
	require.NoError(t, err)
	after, err := ana.Own().ListNotificationPreferencesWithResponse(t.Context())
	require.NoError(t, err)

	require.Equal(t, http.StatusOK, before.StatusCode())
	assert.Equal(t, []client.NotificationPreference{
		{Kind: client.IncidentUpdates, Channels: []client.ContactMethodType{client.ContactMethodTypePush}},
		{Kind: client.ShiftReminders, Channels: []client.ContactMethodType{client.ContactMethodTypeEmail, client.ContactMethodTypePush}},
		{Kind: client.Covers, Channels: []client.ContactMethodType{client.ContactMethodTypeEmail}},
	}, before.JSON200.Items)
	require.Equal(t, http.StatusOK, off.StatusCode())
	assert.Equal(t, client.NotificationPreference{Kind: client.Covers, Custom: true, Channels: []client.ContactMethodType{}}, *off.JSON200, "turned off")
	assert.Equal(t, http.StatusNoContent, reset.StatusCode())
	assert.Equal(t, before.JSON200.Items, after.JSON200.Items)
}

func TestATestPageShowsWhetherEachContactMethodWasReached(t *testing.T) {
	m := murphytest.New(t)
	m.EmailThroughMailpit()
	bo := m.Member(murphytest.Bo)

	sent, err := bo.API.SendTestPageWithResponse(t.Context(), nil, client.TestPageInput{})
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, sent.StatusCode())
	page := bo.WaitForTestPage(sent.JSON202.Id)
	again, err := bo.API.SendTestPageWithResponse(t.Context(), nil, client.TestPageInput{})
	require.NoError(t, err)
	someoneElses, err := m.API.GetTestPageWithResponse(t.Context(), sent.JSON202.Id)
	require.NoError(t, err)

	assert.Equal(t, client.TestDeliveryStatusSent, murphytest.DeliveriesByChannel(page)[client.ContactMethodTypeEmail], "everyone has their email")
	assert.Empty(t, murphytest.Failures(page))
	assert.Equal(t, http.StatusTooManyRequests, again.StatusCode(), "one test page a minute")
	assert.Equal(t, http.StatusNotFound, someoneElses.StatusCode(), "a test page is only its sender's, admins included")
}
