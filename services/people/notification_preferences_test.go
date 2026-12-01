package people_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/services/people"
)

const (
	push    = murphy.ContactMethodType_CONTACT_METHOD_TYPE_PUSH
	email   = murphy.ContactMethodType_CONTACT_METHOD_TYPE_EMAIL
	webhook = murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK
	sms     = murphy.ContactMethodType_CONTACT_METHOD_TYPE_SMS

	updates   = murphy.NotificationKind_NOTIFICATION_KIND_INCIDENT_UPDATES
	reminders = murphy.NotificationKind_NOTIFICATION_KIND_SHIFT_REMINDERS
	covers    = murphy.NotificationKind_NOTIFICATION_KIND_COVERS

	eve = "0195f3a0-0000-7000-8000-0000000000d2"
)

func TestWithoutChoosingSomeoneGetsTheDefaultForEveryKind(t *testing.T) {
	repo := NewMockRepository(t)
	repo.EXPECT().ListNotificationPreferences(mock.Anything, dina).Return(nil, nil)

	preferences, err := people.New(repo).NotificationPreferences(t.Context(), dina)

	require.NoError(t, err)
	assert.Equal(t, []*murphy.NotificationPreference{
		{UserId: dina, Kind: updates, Channels: []murphy.ContactMethodType{push}},
		{UserId: dina, Kind: reminders, Channels: []murphy.ContactMethodType{email, push}},
		{UserId: dina, Kind: covers, Channels: []murphy.ContactMethodType{email}},
	}, preferences, "no webhook by default: nobody has one unless they add it")
}

func TestAChoiceReplacesTheDefaultForThatKindOnly(t *testing.T) {
	repo := NewMockRepository(t)
	chosen := &murphy.NotificationPreference{UserId: dina, Kind: updates, Custom: true}
	repo.EXPECT().ListNotificationPreferences(mock.Anything, dina).Return([]*murphy.NotificationPreference{chosen}, nil)

	preferences, err := people.New(repo).NotificationPreferences(t.Context(), dina)

	require.NoError(t, err)
	assert.Same(t, chosen, preferences[0], "updates turned off")
	assert.False(t, preferences[1].GetCustom())
	assert.False(t, preferences[2].GetCustom())
}

func TestChoosingChannelsSavesEachOnce(t *testing.T) {
	repo := NewMockRepository(t)
	var saved *murphy.NotificationPreference
	repo.EXPECT().SetNotificationPreference(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, preference *murphy.NotificationPreference, _ time.Time) error {
		saved = preference
		return nil
	})

	_, err := people.New(repo).SetNotificationPreference(t.Context(), &murphy.NotificationPreference{UserId: dina, Kind: covers, Channels: []murphy.ContactMethodType{webhook, push, webhook}})

	require.NoError(t, err)
	assert.Equal(t, []murphy.ContactMethodType{webhook, push}, saved.GetChannels())
	assert.True(t, saved.GetCustom())
}

func TestOnlyChannelsMurphyCanSendInformationOnAreAccepted(t *testing.T) {
	repo := NewMockRepository(t)

	_, err := people.New(repo).SetNotificationPreference(t.Context(), &murphy.NotificationPreference{UserId: dina, Kind: covers, Channels: []murphy.ContactMethodType{email, sms}})

	require.ErrorIs(t, err, murphy.ErrInvalid)
	assert.Contains(t, err.Error(), "channels[1] must be push, email or webhook")
	repo.AssertNotCalled(t, "SetNotificationPreference", mock.Anything, mock.Anything, mock.Anything)
}

func TestEveryonesPreferencesAreReadInOneQuery(t *testing.T) {
	repo := NewMockRepository(t)
	chosen := &murphy.NotificationPreference{UserId: eve, Kind: updates, Channels: []murphy.ContactMethodType{webhook}, Custom: true}
	repo.EXPECT().ListNotificationPreferencesOfUsers(mock.Anything, []string{dina, eve}, updates).Return([]*murphy.NotificationPreference{chosen}, nil).Once()

	preferences, err := people.New(repo).NotificationPreferencesOfUsers(t.Context(), []string{dina, eve}, updates)

	require.NoError(t, err)
	assert.Equal(t, []murphy.ContactMethodType{push}, preferences[dina].GetChannels(), "the default")
	assert.Same(t, chosen, preferences[eve])
}
