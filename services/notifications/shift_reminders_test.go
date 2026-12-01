package notifications_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
)

func (d *domain) shiftsAre(checked time.Time, shifts ...*murphy.Shift) {
	d.repo.EXPECT().ShiftCheckedUntil(mock.Anything, mock.Anything).Return(checked, nil)
	d.oncall.EXPECT().AllShifts(mock.Anything, mock.Anything, mock.Anything).Return(shifts, nil)
	d.oncall.EXPECT().ScheduleNames(mock.Anything, mock.Anything).Return(map[string]string{primary: "platform"}, nil).Maybe()
	d.people.EXPECT().NotificationPreferencesOfUsers(mock.Anything, mock.Anything, murphy.NotificationKind_NOTIFICATION_KIND_SHIFT_REMINDERS).Return(map[string]*murphy.NotificationPreference{
		ana: {UserId: ana, Kind: murphy.NotificationKind_NOTIFICATION_KIND_SHIFT_REMINDERS, Channels: []murphy.ContactMethodType{murphy.ContactMethodType_CONTACT_METHOD_TYPE_EMAIL}},
	}, nil).Maybe()
}

func shift(user string, from, to time.Time) *murphy.Shift {
	return &murphy.Shift{ScheduleId: primary, UserId: user, StartsAt: timestamppb.New(from), EndsAt: timestamppb.New(to)}
}

func TestAShiftStartingInAnHourRemindsThePersonOnTheChannelsTheyChose(t *testing.T) {
	d := newDomain(t)
	checked := time.Now().UTC().Add(-time.Minute)
	starts := time.Now().Add(time.Hour - 30*time.Second)
	d.shiftsAre(checked, shift(ana, starts, starts.Add(8*time.Hour)))
	d.people.EXPECT().ActiveUserTimeZones(mock.Anything, []string{ana}).Return(map[string]string{ana: "Europe/Lisbon"}, nil)

	require.NoError(t, d.service.RemindShifts(t.Context()))

	require.Len(t, d.recorded.Notifications, 1, "by email only, as Ana chose")
	reminder := d.recorded.Notifications[0]
	assert.Equal(t, murphy.NotificationReason_NOTIFICATION_REASON_SHIFT_STARTING, reminder.GetReason())
	assert.Equal(t, murphy.ContactMethodType_CONTACT_METHOD_TYPE_EMAIL, reminder.GetContactMethod().GetType())
	assert.Equal(t, "platform", reminder.GetShiftReminder().GetScheduleName())
	assert.Equal(t, "Europe/Lisbon", reminder.GetShiftReminder().GetTimeZone())
	assert.Nil(t, reminder.GetIncident())
	assert.Equal(t, checked, d.recorded.ShiftCheck.Previously, "only if nobody else checked these minutes first")
}

func TestAShiftThatJustEndedTellsThePersonLeaving(t *testing.T) {
	d := newDomain(t)
	ended := time.Now().Add(-10 * time.Second)
	d.shiftsAre(time.Now().UTC().Add(-time.Minute), shift(ana, ended.Add(-8*time.Hour), ended))
	d.people.EXPECT().ActiveUserTimeZones(mock.Anything, []string{ana}).Return(map[string]string{ana: "UTC"}, nil)

	require.NoError(t, d.service.RemindShifts(t.Context()))

	require.Len(t, d.recorded.Notifications, 1)
	assert.Equal(t, murphy.NotificationReason_NOTIFICATION_REASON_SHIFT_ENDED, d.recorded.Notifications[0].GetReason())
}

func TestSomeoneNoLongerActiveIsNotReminded(t *testing.T) {
	d := newDomain(t)
	starts := time.Now().Add(time.Hour - 30*time.Second)
	d.shiftsAre(time.Now().UTC().Add(-time.Minute), shift(ana, starts, starts.Add(time.Hour)))
	d.people.EXPECT().ActiveUserTimeZones(mock.Anything, []string{ana}).Return(map[string]string{}, nil)

	require.NoError(t, d.service.RemindShifts(t.Context()))

	assert.Empty(t, d.recorded.Notifications)
	assert.NotNil(t, d.recorded.ShiftCheck, "the minutes are still checked")
}

func TestAfterAnOutageOnlyTheLastTenMinutesAreCaughtUp(t *testing.T) {
	d := newDomain(t)
	d.repo.EXPECT().ShiftCheckedUntil(mock.Anything, mock.Anything).Return(time.Now().UTC().Add(-3*time.Hour), nil)
	var windows []time.Time
	d.oncall.EXPECT().AllShifts(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, from, _ time.Time) ([]*murphy.Shift, error) {
		windows = append(windows, from)
		return nil, nil
	})

	require.NoError(t, d.service.RemindShifts(t.Context()))

	require.Len(t, windows, 2)
	assert.WithinDuration(t, time.Now().Add(-10*time.Minute+time.Hour), windows[0], 2*time.Second, "shifts starting within the hour, from ten minutes ago")
}
