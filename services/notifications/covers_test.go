package notifications_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
)

func overrideBy(user string, from, to time.Time) *murphy.Override {
	return &murphy.Override{Id: murphy.NewID(), ScheduleId: primary, UserId: user, StartsAt: timestamppb.New(from), EndsAt: timestamppb.New(to)}
}

func (d *domain) coversAre(override *murphy.Override, covered ...*murphy.Shift) {
	d.oncall.EXPECT().ShiftsWithout(mock.Anything, override).Return("platform", covered, nil)
	d.people.EXPECT().UserNames(mock.Anything, []string{override.GetUserId()}).Return(map[string]string{override.GetUserId(): "Ana Costa"}, nil)
	d.people.EXPECT().ActiveUserTimeZones(mock.Anything, mock.Anything).Return(map[string]string{ana: "UTC", bo: "UTC"}, nil)
	webhook := []murphy.ContactMethodType{murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK}
	d.wants[murphy.NotificationKind_NOTIFICATION_KIND_COVERS] = map[string][]murphy.ContactMethodType{ana: webhook, bo: webhook}
}

func TestAnOverrideTellsWhoCoversAndEveryoneWhoseShiftItTakes(t *testing.T) {
	d := newDomain(t)
	from := time.Now().Add(time.Hour)
	override := overrideBy(ana, from, from.Add(4*time.Hour))
	d.coversAre(override, shift(bo, from, from.Add(2*time.Hour)), shift(ana, from.Add(2*time.Hour), from.Add(4*time.Hour)))

	require.NoError(t, d.service.OverrideCreated(t.Context(), "message-1", override))

	require.Len(t, d.recorded.Notifications, 2, "Ana once, though she'd have been on call for part of it anyway, and Bo")
	told := map[string]*murphy.Notification{}
	for _, notification := range d.recorded.Notifications {
		told[notification.GetUserId()] = notification
	}
	assert.Equal(t, override.GetEndsAt().AsTime(), told[ana].GetCover().GetShift().GetEndsAt().AsTime(), "Ana hears of the whole override")
	assert.Equal(t, from.Add(2*time.Hour).Unix(), told[bo].GetCover().GetShift().GetEndsAt().AsTime().Unix(), "Bo hears of his part")
	assert.Equal(t, "Ana Costa", told[bo].GetCover().GetCoveringName())
	assert.Equal(t, murphy.NotificationReason_NOTIFICATION_REASON_OVERRIDE_CREATED, told[bo].GetReason())
	assert.Equal(t, "message-1", d.recorded.MessageID)
}

func TestAnOverrideThatAlreadyEndedTellsNobody(t *testing.T) {
	d := newDomain(t)
	override := overrideBy(ana, time.Now().Add(-3*time.Hour), time.Now().Add(-time.Hour))

	require.NoError(t, d.service.OverrideDeleted(t.Context(), "message-1", override))

	assert.Empty(t, d.recorded.Notifications)
	assert.Equal(t, "message-1", d.recorded.MessageID, "the message is still handled once")
}
