package storagetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/services/oncall"
)

const maxID = "ffffffff-ffff-ffff-ffff-ffffffffffff"

var start = time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)

func Run(t *testing.T, open func(t *testing.T) oncall.Repository) {
	t.Run("stores and reads back a schedule with its layers in order", func(t *testing.T) {
		repo := open(t)
		ana, bo, cy := murphy.NewID(), murphy.NewID(), murphy.NewID()
		team := murphy.NewID()
		schedule := newSchedule("primary", []string{team},
			layer("weekdays", 24*time.Hour, cy, ana, bo),
			layer("weekends", 7*24*time.Hour, bo),
		)

		require.NoError(t, repo.CreateSchedule(t.Context(), schedule))
		got, err := repo.GetSchedule(t.Context(), schedule.GetId())

		require.NoError(t, err)
		assert.Equal(t, "primary", got.GetName())
		assert.Equal(t, "Europe/Malta", got.GetTimeZone())
		assert.Equal(t, []string{team}, got.GetTeamIds())
		require.Len(t, got.GetLayers(), 2)
		assert.Equal(t, "weekdays", got.GetLayers()[0].GetName())
		assert.Equal(t, []string{cy, ana, bo}, got.GetLayers()[0].GetParticipants())
		assert.Equal(t, 24*time.Hour, got.GetLayers()[0].GetTurnLength().AsDuration())
		assert.Equal(t, start, got.GetLayers()[0].GetStartsAt().AsTime())
		assert.Equal(t, "weekends", got.GetLayers()[1].GetName())
		assert.Equal(t, []string{bo}, got.GetLayers()[1].GetParticipants())
	})

	t.Run("updating a schedule replaces its teams and layers", func(t *testing.T) {
		repo := open(t)
		ana, bo := murphy.NewID(), murphy.NewID()
		schedule := newSchedule("primary", []string{murphy.NewID(), murphy.NewID()}, layer("old", time.Hour, ana, bo))
		require.NoError(t, repo.CreateSchedule(t.Context(), schedule))

		schedule.TeamIds = nil
		schedule.Layers = []*murphy.Layer{layer("new", 2*time.Hour, bo)}
		require.NoError(t, repo.UpdateSchedule(t.Context(), schedule))

		got, err := repo.GetSchedule(t.Context(), schedule.GetId())
		require.NoError(t, err)
		assert.Empty(t, got.GetTeamIds())
		require.Len(t, got.GetLayers(), 1)
		assert.Equal(t, "new", got.GetLayers()[0].GetName())
		assert.Equal(t, []string{bo}, got.GetLayers()[0].GetParticipants())
	})

	t.Run("searches schedules by name, ignoring case", func(t *testing.T) {
		repo := open(t)
		payments := newSchedule("Payments Platform", nil, layer("l", time.Hour, murphy.NewID()))
		identity := newSchedule("Identity", nil, layer("l", time.Hour, murphy.NewID()))
		for _, schedule := range []*murphy.Schedule{payments, identity} {
			require.NoError(t, repo.CreateSchedule(t.Context(), schedule))
		}

		found, err := repo.ListSchedules(t.Context(), "", "PAYMENTS", maxID, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{payments.GetId()}, scheduleIDs(found))
	})

	t.Run("keeps schedule names that differ only in case as separate schedules", func(t *testing.T) {
		repo := open(t)
		require.NoError(t, repo.CreateSchedule(t.Context(), newSchedule("payments", nil, layer("l", time.Hour, murphy.NewID()))))

		require.NoError(t, repo.CreateSchedule(t.Context(), newSchedule("Payments", nil, layer("l", time.Hour, murphy.NewID()))))
	})

	t.Run("lists schedules newest first, optionally of one team", func(t *testing.T) {
		repo := open(t)
		platform, payments := murphy.NewID(), murphy.NewID()
		shared := newSchedule("shared", []string{platform, payments}, layer("l", time.Hour, murphy.NewID()))
		own := newSchedule("own", []string{payments}, layer("l", time.Hour, murphy.NewID()))
		none := newSchedule("none", nil, layer("l", time.Hour, murphy.NewID()))
		for _, schedule := range []*murphy.Schedule{shared, own, none} {
			require.NoError(t, repo.CreateSchedule(t.Context(), schedule))
		}

		all, err := repo.ListSchedules(t.Context(), "", "", maxID, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{none.GetId(), own.GetId(), shared.GetId()}, scheduleIDs(all))

		ofPayments, err := repo.ListSchedules(t.Context(), payments, "", maxID, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{own.GetId(), shared.GetId()}, scheduleIDs(ofPayments))
		assert.ElementsMatch(t, []string{platform, payments}, ofPayments[1].GetTeamIds())

		page, err := repo.ListSchedules(t.Context(), payments, "", own.GetId(), 10)
		require.NoError(t, err)
		assert.Equal(t, []string{shared.GetId()}, scheduleIDs(page))
	})

	t.Run("lists overrides that have not ended, by start", func(t *testing.T) {
		repo := open(t)
		schedule := newSchedule("primary", nil, layer("l", time.Hour, murphy.NewID()))
		require.NoError(t, repo.CreateSchedule(t.Context(), schedule))
		past := newOverride(schedule, start.Add(-2*time.Hour), start.Add(-time.Hour))
		later := newOverride(schedule, start.Add(2*time.Hour), start.Add(3*time.Hour))
		current := newOverride(schedule, start.Add(-time.Hour), start.Add(time.Hour))
		for _, override := range []*murphy.Override{past, later, current} {
			require.NoError(t, repo.CreateOverride(t.Context(), override, newMessage()))
		}

		got, err := repo.ListOverrides(t.Context(), schedule.GetId(), start)

		require.NoError(t, err)
		require.Len(t, got, 2)
		assert.Equal(t, current.GetId(), got[0].GetId())
		assert.Equal(t, later.GetId(), got[1].GetId())
	})

	t.Run("deleting a schedule deletes its overrides", func(t *testing.T) {
		repo := open(t)
		schedule := newSchedule("primary", nil, layer("l", time.Hour, murphy.NewID()))
		require.NoError(t, repo.CreateSchedule(t.Context(), schedule))
		override := newOverride(schedule, start, start.Add(time.Hour))
		require.NoError(t, repo.CreateOverride(t.Context(), override, newMessage()))

		require.NoError(t, repo.DeleteSchedule(t.Context(), schedule.GetId()))

		assert.ErrorIs(t, repo.DeleteOverride(t.Context(), override.GetId(), newMessage()), murphy.ErrNotFound)
	})

	t.Run("reads many schedules, and the overrides covering a moment, in one call each", func(t *testing.T) {
		repo := open(t)
		ana := murphy.NewID()
		first := newSchedule("first", nil, layer("l", time.Hour, ana))
		second := newSchedule("second", nil, layer("l", 2*time.Hour, murphy.NewID()))
		require.NoError(t, repo.CreateSchedule(t.Context(), first))
		require.NoError(t, repo.CreateSchedule(t.Context(), second))
		covering := newOverride(first, start, start.Add(time.Hour))
		ended := newOverride(first, start.Add(-2*time.Hour), start.Add(-time.Hour))
		later := newOverride(second, start.Add(time.Hour), start.Add(2*time.Hour))
		for _, override := range []*murphy.Override{covering, ended, later} {
			require.NoError(t, repo.CreateOverride(t.Context(), override, newMessage()))
		}

		schedules, err := repo.GetSchedules(t.Context(), []string{first.GetId(), second.GetId(), murphy.NewID()})
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{first.GetId(), second.GetId()}, scheduleIDs(schedules))
		for _, schedule := range schedules {
			require.Len(t, schedule.GetLayers(), 1)
		}

		overrides, err := repo.ListOverridesDuring(t.Context(), []string{first.GetId(), second.GetId()}, start.Add(30*time.Minute), start.Add(30*time.Minute))
		require.NoError(t, err)
		require.Len(t, overrides[first.GetId()], 1)
		assert.Equal(t, covering.GetId(), overrides[first.GetId()][0].GetId())
		assert.Empty(t, overrides[second.GetId()])
	})

	t.Run("tells a schedule's teams, and whether it exists at all", func(t *testing.T) {
		repo := open(t)
		payments, platform := murphy.NewID(), murphy.NewID()
		shared := newSchedule("shared", []string{payments, platform}, layer("l", time.Hour, murphy.NewID()))
		orphan := newSchedule("orphan", nil, layer("l", time.Hour, murphy.NewID()))
		require.NoError(t, repo.CreateSchedule(t.Context(), shared))
		require.NoError(t, repo.CreateSchedule(t.Context(), orphan))

		teams, err := repo.TeamsOfSchedule(t.Context(), shared.GetId())
		require.NoError(t, err)
		none, err := repo.TeamsOfSchedule(t.Context(), orphan.GetId())
		require.NoError(t, err)
		_, missing := repo.TeamsOfSchedule(t.Context(), murphy.NewID())

		assert.ElementsMatch(t, []string{payments, platform}, teams)
		assert.Empty(t, none)
		assert.ErrorIs(t, missing, murphy.ErrNotFound)
	})

	t.Run("finds the schedules people take turns in or cover right now, newest first", func(t *testing.T) {
		repo := open(t)
		ana, bo := murphy.NewID(), murphy.NewID()
		rotation := newSchedule("rotation", nil, layer("l", time.Hour, ana))
		covered := newSchedule("covered", nil, layer("l", time.Hour, murphy.NewID()))
		later := newSchedule("later", nil, layer("l", time.Hour, murphy.NewID()))
		other := newSchedule("other", nil, layer("l", time.Hour, murphy.NewID()))
		for _, schedule := range []*murphy.Schedule{rotation, covered, later, other} {
			require.NoError(t, repo.CreateSchedule(t.Context(), schedule))
		}
		now := time.Now()
		cover := newOverride(covered, now.Add(-time.Hour), now.Add(time.Hour))
		cover.UserId = bo
		future := newOverride(later, now.Add(time.Hour), now.Add(2*time.Hour))
		future.UserId = bo
		require.NoError(t, repo.CreateOverride(t.Context(), cover, newMessage()))
		require.NoError(t, repo.CreateOverride(t.Context(), future, newMessage()))

		got, err := repo.SchedulesOfUsers(t.Context(), []string{ana, bo}, now, now, maxID, 10)
		require.NoError(t, err)
		page, err := repo.SchedulesOfUsers(t.Context(), []string{ana, bo}, now, now, covered.GetId(), 10)
		require.NoError(t, err)

		assert.Equal(t, []string{covered.GetId(), rotation.GetId()}, got)
		assert.Equal(t, []string{rotation.GetId()}, page)
	})

	t.Run("keeps an override's event with it until scheduler has published it", func(t *testing.T) {
		repo := open(t)
		schedule := newSchedule("covered", nil, layer("l", time.Hour, murphy.NewID()))
		require.NoError(t, repo.CreateSchedule(t.Context(), schedule))
		now := time.Now()
		override := newOverride(schedule, now, now.Add(time.Hour))
		created, deleted := newMessage(), newMessage()
		require.NoError(t, repo.CreateOverride(t.Context(), override, created))
		require.NoError(t, repo.DeleteOverride(t.Context(), override.GetId(), deleted))
		missing := repo.DeleteOverride(t.Context(), murphy.NewID(), newMessage())

		due, err := repo.ClaimDueMessages(t.Context(), now.Add(time.Minute), 10, time.Minute)
		require.NoError(t, err)
		again, err := repo.ClaimDueMessages(t.Context(), now.Add(time.Minute), 10, time.Minute)
		require.NoError(t, err)
		require.NoError(t, repo.DeleteMessages(t.Context(), []string{created.ID, deleted.ID}))
		after, err := repo.ClaimDueMessages(t.Context(), now.Add(time.Hour), 10, time.Minute)
		require.NoError(t, err)

		assert.ErrorIs(t, missing, murphy.ErrNotFound)
		assert.ElementsMatch(t, []string{created.ID, deleted.ID}, messageIDs(due), "nothing for an override that wasn't there")
		assert.Empty(t, again, "claimed until the lease ends")
		assert.Empty(t, after)
	})

	t.Run("finds overrides and the schedules people cover anywhere in a period", func(t *testing.T) {
		repo := open(t)
		bo := murphy.NewID()
		covered := newSchedule("covered", nil, layer("l", time.Hour, murphy.NewID()))
		quiet := newSchedule("quiet", nil, layer("l", time.Hour, murphy.NewID()))
		require.NoError(t, repo.CreateSchedule(t.Context(), covered))
		require.NoError(t, repo.CreateSchedule(t.Context(), quiet))
		now := time.Now()
		tomorrow := newOverride(covered, now.Add(24*time.Hour), now.Add(26*time.Hour))
		tomorrow.UserId = bo
		nextMonth := newOverride(quiet, now.Add(40*24*time.Hour), now.Add(41*24*time.Hour))
		nextMonth.UserId = bo
		require.NoError(t, repo.CreateOverride(t.Context(), tomorrow, newMessage()))
		require.NoError(t, repo.CreateOverride(t.Context(), nextMonth, newMessage()))

		schedules, err := repo.SchedulesOfUsers(t.Context(), []string{bo}, now, now.Add(7*24*time.Hour), maxID, 10)
		require.NoError(t, err)
		overrides, err := repo.ListOverridesDuring(t.Context(), []string{covered.GetId(), quiet.GetId()}, now, now.Add(7*24*time.Hour))
		require.NoError(t, err)

		assert.Equal(t, []string{covered.GetId()}, schedules, "only the week asked about")
		require.Len(t, overrides[covered.GetId()], 1)
		assert.Equal(t, tomorrow.GetId(), overrides[covered.GetId()][0].GetId())
		assert.Empty(t, overrides[quiet.GetId()])
	})

	t.Run("names many schedules in one call", func(t *testing.T) {
		repo := open(t)
		first := newSchedule("first", nil, layer("l", time.Hour, murphy.NewID()))
		second := newSchedule("second", nil, layer("l", time.Hour, murphy.NewID()))
		require.NoError(t, repo.CreateSchedule(t.Context(), first))
		require.NoError(t, repo.CreateSchedule(t.Context(), second))

		got, err := repo.ScheduleNames(t.Context(), []string{second.GetId(), murphy.NewID(), first.GetId()})

		require.NoError(t, err)
		assert.Equal(t, map[string]string{first.GetId(): "first", second.GetId(): "second"}, got)
	})

	t.Run("reports missing schedules and overrides", func(t *testing.T) {
		repo := open(t)
		_, err := repo.GetSchedule(t.Context(), murphy.NewID())
		assert.ErrorIs(t, err, murphy.ErrNotFound)
		ghost := newSchedule("ghost", nil, layer("l", time.Hour, murphy.NewID()))
		assert.ErrorIs(t, repo.UpdateSchedule(t.Context(), ghost), murphy.ErrNotFound)
		assert.ErrorIs(t, repo.DeleteSchedule(t.Context(), murphy.NewID()), murphy.ErrNotFound)
		assert.ErrorIs(t, repo.DeleteOverride(t.Context(), murphy.NewID(), newMessage()), murphy.ErrNotFound)
	})

	t.Run("refuses a second schedule with the same name", func(t *testing.T) {
		repo := open(t)
		require.NoError(t, repo.CreateSchedule(t.Context(), newSchedule("primary", nil, layer("l", time.Hour, murphy.NewID()))))

		err := repo.CreateSchedule(t.Context(), newSchedule("primary", nil, layer("l", time.Hour, murphy.NewID())))

		assert.ErrorIs(t, err, murphy.ErrConflict)
	})
}

func newSchedule(name string, teams []string, layers ...*murphy.Layer) *murphy.Schedule {
	now := murphy.Now()
	return &murphy.Schedule{
		Id: murphy.NewID(), Name: name, TimeZone: "Europe/Malta", TeamIds: teams, Layers: layers,
		CreatedAt: now, UpdatedAt: now,
	}
}

func layer(name string, turn time.Duration, participants ...string) *murphy.Layer {
	return &murphy.Layer{Name: name, Participants: participants, TurnLength: durationpb.New(turn), StartsAt: timestamppb.New(start)}
}

func newOverride(schedule *murphy.Schedule, from, to time.Time) *murphy.Override {
	now := murphy.Now()
	return &murphy.Override{
		Id: murphy.NewID(), ScheduleId: schedule.GetId(), UserId: murphy.NewID(),
		StartsAt: timestamppb.New(from), EndsAt: timestamppb.New(to), CreatedAt: now, UpdatedAt: now,
	}
}

func scheduleIDs(schedules []*murphy.Schedule) []string {
	ids := make([]string, len(schedules))
	for i, schedule := range schedules {
		ids[i] = schedule.GetId()
	}
	return ids
}

func newMessage() *oncall.ScheduledMessage {
	return &oncall.ScheduledMessage{ID: murphy.NewID(), DueAt: time.Now(), Envelope: []byte("an override event")}
}

func messageIDs(messages []*oncall.ScheduledMessage) []string {
	ids := make([]string, len(messages))
	for i, message := range messages {
		ids[i] = message.ID
	}
	return ids
}
